package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"pixiv-tagbot/internal/config"
	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/telegram"
)

const (
	pendingPublishTTL = 24 * time.Hour
	pendingCommentTTL = 15 * time.Minute
)

type pendingPublish struct {
	chatID    int64
	art       model.Artwork
	r         config.ResolvedPreset
	body      string
	pages     []downloadedPage
	busy      bool
	createdAt time.Time
}

type pendingComment struct {
	art       model.Artwork
	r         config.ResolvedPreset
	docs      []downloadedPage
	tempDir   string
	createdAt time.Time
}

type persistedPage struct {
	Path     string `json:"path"`
	FileName string `json:"file_name"`
}

type persistedPendingPublish struct {
	ChatID    int64                 `json:"chat_id"`
	Art       model.Artwork         `json:"art"`
	Preset    config.ResolvedPreset `json:"preset"`
	Body      string                `json:"body"`
	Pages     []persistedPage       `json:"pages,omitempty"`
	CreatedAt time.Time             `json:"created_at"`
}

type pendingPublishStore struct {
	Seq   int64                              `json:"seq"`
	Items map[string]persistedPendingPublish `json:"items"`
}

// LoadPendingPublish restores publishable preview cards persisted before a
// restart and remembers path for subsequent saves. Missing files and expired
// items are ignored.
func (s *Service) LoadPendingPublish(path string) error {
	path = strings.TrimSpace(path)
	s.publishMu.Lock()
	s.pendingPublishPath = path
	s.publishMu.Unlock()
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read pending publish records: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	var doc pendingPublishStore
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse pending publish records: %w", err)
	}
	now := s.now()
	loaded := make(map[string]*pendingPublish, len(doc.Items))
	for token, item := range doc.Items {
		if token == "" || item.Art.ID <= 0 || now.Sub(item.CreatedAt) > pendingPublishTTL {
			continue
		}
		pages := make([]downloadedPage, len(item.Pages))
		for i, pg := range item.Pages {
			pages[i] = downloadedPage{path: pg.Path, fileName: pg.FileName}
		}
		loaded[token] = &pendingPublish{
			chatID:    item.ChatID,
			art:       item.Art,
			r:         item.Preset,
			body:      item.Body,
			pages:     pages,
			createdAt: item.CreatedAt,
		}
	}
	s.publishMu.Lock()
	if s.pendingPublish == nil {
		s.pendingPublish = make(map[string]*pendingPublish)
	}
	for token, p := range loaded {
		s.pendingPublish[token] = p
	}
	if doc.Seq > s.publishSeq {
		s.publishSeq = doc.Seq
	}
	for token := range s.pendingPublish {
		if seq := pendingTokenSeq(token); seq > s.publishSeq {
			s.publishSeq = seq
		}
	}
	s.publishMu.Unlock()
	return nil
}

func pendingTokenSeq(token string) int64 {
	if i := strings.LastIndex(token, "-"); i >= 0 {
		if n, err := strconv.ParseInt(token[i+1:], 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func (s *Service) savePendingLocked() {
	path := s.pendingPublishPath
	if path == "" {
		return
	}
	doc := pendingPublishStore{Seq: s.publishSeq, Items: make(map[string]persistedPendingPublish, len(s.pendingPublish))}
	for token, p := range s.pendingPublish {
		pages := make([]persistedPage, len(p.pages))
		for i, pg := range p.pages {
			pages[i] = persistedPage{Path: pg.path, FileName: pg.fileName}
		}
		doc.Items[token] = persistedPendingPublish{
			ChatID:    p.chatID,
			Art:       p.art,
			Preset:    p.r,
			Body:      p.body,
			Pages:     pages,
			CreatedAt: p.createdAt,
		}
	}
	if err := writeJSONAtomic(path, doc); err != nil {
		s.log.Error("failed to save pending publish records", "path", path, "err", err)
	}
}

// SetPublishTargets enables the preview -> approve -> channel + comments flow.
// With channelID == 0 the bot keeps its legacy direct-send behavior.
func (s *Service) SetPublishTargets(channelID, commentGroupID int64) {
	s.publishMu.Lock()
	s.channelID = channelID
	s.commentGroupID = commentGroupID
	s.publishMu.Unlock()
}

func (s *Service) publishEnabled() bool {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	return s.channelID != 0
}

func (s *Service) registerPendingPublish(chatID int64, art model.Artwork, r config.ResolvedPreset, body string, pages []downloadedPage) string {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	now := s.now()
	for token, p := range s.pendingPublish {
		if now.Sub(p.createdAt) > pendingPublishTTL {
			delete(s.pendingPublish, token)
		}
	}
	s.publishSeq++
	token := fmt.Sprintf("%d-%d", art.ID, s.publishSeq)
	s.pendingPublish[token] = &pendingPublish{
		chatID:    chatID,
		art:       art,
		r:         r,
		body:      body,
		pages:     append([]downloadedPage(nil), pages...),
		createdAt: now,
	}
	s.savePendingLocked()
	return token
}

// handlePublishCallback handles the "✅ 发到频道" button on a preview message.
func (s *Service) handlePublishCallback(ctx context.Context, chatID, msgID int64, data string) error {
	token := strings.TrimPrefix(data, "pub:")
	if token == "sent" {
		return nil
	}
	s.publishMu.Lock()
	p := s.pendingPublish[token]
	if p == nil {
		s.publishMu.Unlock()
		return s.msg.EditRichMessageText(ctx, chatID, msgID, l10n.T(s.lang(), "publish.expired", nil), "")
	}
	if p.busy {
		s.publishMu.Unlock()
		return nil
	}
	p.busy = true
	art, r, body, pages := p.art, p.r, p.body, p.pages
	s.publishMu.Unlock()

	if err := s.msg.EditRichMessageText(ctx, chatID, msgID, renderFeedbackWithStatus(s.lang(), body, s.t("publish.sending"), "", art.URL, false), ""); err != nil {
		s.log.Warn("failed to update feedback status", "artwork_id", art.ID, "stage", "sending", "err", err)
	}

	runCtx, cancel := context.WithTimeout(ctx, pickTimeout)
	defer cancel()
	err := s.publishArtworkToChannel(runCtx, art, r, pages)
	if err != nil {
		s.log.Error("failed to publish to channel", "artwork_id", art.ID, "err", err)
		s.publishMu.Lock()
		if cur := s.pendingPublish[token]; cur != nil {
			cur.busy = false
		}
		s.publishMu.Unlock()
		if editErr := s.msg.EditRichMessageText(ctx, chatID, msgID, renderFeedbackWithStatus(s.lang(), body, s.tf("publish.failed", map[string]any{"Err": escapeHTML(err.Error())}), token, art.URL, false), ""); editErr != nil {
			s.log.Warn("failed to update feedback status", "artwork_id", art.ID, "stage", "failed", "err", editErr)
		}
		return nil
	}

	s.publishMu.Lock()
	delete(s.pendingPublish, token)
	s.savePendingLocked()
	s.publishMu.Unlock()
	if err := s.msg.EditRichMessageText(ctx, chatID, msgID, renderFeedbackWithStatus(s.lang(), body, "", "", art.URL, true), ""); err != nil {
		s.log.Warn("failed to update feedback status", "artwork_id", art.ID, "stage", "sent", "err", err)
	}
	return nil
}

// publishArtworkToChannel sends the photo album to the channel and keeps the
// downloaded originals pending until Telegram auto-forwards the post to the
// linked discussion group.
func (s *Service) publishArtworkToChannel(ctx context.Context, art model.Artwork, r config.ResolvedPreset, previewPages []downloadedPage) error {
	s.publishMu.Lock()
	channelID, commentGroupID := s.channelID, s.commentGroupID
	s.publishMu.Unlock()
	if channelID == 0 {
		return errors.New(s.t("publish.no_channel"))
	}

	tempDir, err := os.MkdirTemp("", "pixiv-tagbot-pub-*")
	if err != nil {
		return errors.New(s.tf("publish.tempdir_failed", map[string]any{"Err": err.Error()}))
	}
	keepDir := false
	defer func() {
		if !keepDir {
			_ = os.RemoveAll(tempDir)
		}
	}()

	pages, reused := movePreviewPages(previewPages, len(art.Pages), tempDir)
	if reused {
		s.log.Info("reusing preview originals", "artwork_id", art.ID, "pages", len(pages))
	} else {
		var dlFailed int
		var dlTooBig bool
		pages, dlFailed, dlTooBig = s.downloadPages(ctx, tempDir, art, "photo")
		if len(pages) == 0 {
			if dlTooBig {
				return errors.New(s.tf("service.reason.telegram_error", map[string]any{"Err": tooBigFileError("photo", 0).Error()}))
			}
			return errors.New(s.tn("publish.download_failed", dlFailed, map[string]any{"Count": dlFailed}))
		}
	}
	var docs []downloadedPage
	if commentGroupID != 0 {
		docs = pages
	}

	sent, failed, firstMsgID, tooBig, sendErr := s.sendDownloaded(ctx, channelID, art, r, pages, "photo", true, 0)
	if sent == 0 || firstMsgID == 0 {
		if sendErr != nil {
			return errors.New(s.tf("service.reason.telegram_error", map[string]any{"Err": sendErr.Error()}))
		}
		if tooBig {
			return errors.New(s.tf("service.reason.telegram_error", map[string]any{"Err": tooBigFileError("photo", 0).Error()}))
		}
		return errors.New(s.tn("publish.channel_send_failed", failed, map[string]any{"Count": failed}))
	}

	if commentGroupID != 0 {
		now := s.now()
		s.publishMu.Lock()
		for id, pc := range s.pendingComments {
			if now.Sub(pc.createdAt) > pendingCommentTTL {
				_ = os.RemoveAll(pc.tempDir)
				delete(s.pendingComments, id)
			}
		}
		s.pendingComments[firstMsgID] = &pendingComment{
			art:       art,
			r:         r,
			docs:      docs,
			tempDir:   tempDir,
			createdAt: now,
		}
		s.publishMu.Unlock()
		keepDir = true
	}

	s.log.Info("published to channel", "artwork_id", art.ID, "channel_msg_id", firstMsgID, "sent", sent, "failed", failed)
	return nil
}

// HandleDiscussionForward catches the automatic forward of a channel post in
// the linked discussion group and replies with the original documents, which
// places them in the post's comment section.
func (s *Service) HandleDiscussionForward(ctx context.Context, msg *telegram.Message) error {
	if msg == nil || !msg.IsAutomaticForward || msg.ForwardOrigin == nil {
		return nil
	}
	if msg.ForwardOrigin.Type != "" && msg.ForwardOrigin.Type != "channel" {
		return nil
	}
	channelMsgID := msg.ForwardOrigin.MessageID
	if channelMsgID == 0 {
		return nil
	}

	s.publishMu.Lock()
	commentGroupID := s.commentGroupID
	if commentGroupID == 0 || msg.Chat.ID != commentGroupID {
		s.publishMu.Unlock()
		return nil
	}
	pc := s.pendingComments[channelMsgID]
	if pc == nil {
		s.publishMu.Unlock()
		return nil
	}
	delete(s.pendingComments, channelMsgID)
	s.publishMu.Unlock()

	defer os.RemoveAll(pc.tempDir)
	runCtx, cancel := context.WithTimeout(ctx, pickTimeout)
	defer cancel()
	sent, failed, _, _, _ := s.sendDownloaded(runCtx, commentGroupID, pc.art, pc.r, pc.docs, "document", false, msg.MessageID)
	s.log.Info("originals sent to comment thread", "artwork_id", pc.art.ID, "thread_msg_id", msg.MessageID, "sent", sent, "failed", failed)
	return nil
}

var (
	channelPostLinkRE  = regexp.MustCompile(`\b(?:https?://)?t\.me/([A-Za-z0-9_]{4,})/(\d+)`)
	pixivArtworkRE     = regexp.MustCompile(`pixiv\.net/(?:[A-Za-z]{2}/)?artworks/(\d+)`)
	telegramInputRE    = regexp.MustCompile(`<input[^>]*>`)
	telegramAttrRE     = regexp.MustCompile(`(name|value)="([^"]*)"`)
	telegramWebBaseURL = "https://t.me"
	telegramWebClient  = &http.Client{Timeout: 15 * time.Second}
)

type commentFillRequest struct {
	channelUsername string
	channelPostID   int64
	artworkID       int
}

func parseCommentFillRequest(text string) (commentFillRequest, bool) {
	m := channelPostLinkRE.FindStringSubmatch(text)
	if len(m) < 3 {
		return commentFillRequest{}, false
	}
	postID, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil || postID <= 0 {
		return commentFillRequest{}, false
	}
	req := commentFillRequest{channelUsername: m[1], channelPostID: postID}
	if pm := pixivArtworkRE.FindStringSubmatch(text); len(pm) > 1 {
		if id, err := strconv.Atoi(pm[1]); err == nil && id > 0 {
			req.artworkID = id
		}
	}
	if req.artworkID == 0 {
		rest := strings.Replace(text, m[0], " ", 1)
		for _, field := range strings.Fields(rest) {
			if id, err := strconv.Atoi(field); err == nil && id > 0 {
				req.artworkID = id
				break
			}
		}
	}
	return req, true
}

func fetchTelegramWeb(ctx context.Context, path string, lang l10n.Lang) (string, error) {
	url := telegramWebBaseURL + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := telegramWebClient.Do(req)
	if err != nil {
		return "", errors.New(l10n.T(lang, "publish.request_failed", map[string]any{"URL": url, "Err": err.Error()}))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New(l10n.T(lang, "publish.request_status_failed", map[string]any{"URL": url, "Status": resp.StatusCode}))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", errors.New(l10n.T(lang, "publish.read_page_failed", map[string]any{"Err": err.Error()}))
	}
	return string(data), nil
}

func parseHiddenInputs(page string) map[string]string {
	fields := make(map[string]string)
	for _, tag := range telegramInputRE.FindAllString(page, -1) {
		var name, value string
		for _, m := range telegramAttrRE.FindAllStringSubmatch(tag, -1) {
			if m[1] == "name" {
				name = m[2]
			} else if m[1] == "value" {
				value = m[2]
			}
		}
		if name != "" {
			fields[name] = value
		}
	}
	return fields
}

func fetchChannelPostArtworkID(ctx context.Context, username string, postID int64, lang l10n.Lang) (int, error) {
	page, err := fetchTelegramWeb(ctx, fmt.Sprintf("/%s/%d?embed=1", username, postID), lang)
	if err != nil {
		return 0, err
	}
	m := pixivArtworkRE.FindStringSubmatch(page)
	if len(m) < 2 {
		return 0, errors.New(l10n.T(lang, "publish.artwork_id_not_found", nil))
	}
	id, err := strconv.Atoi(m[1])
	if err != nil || id <= 0 {
		return 0, errors.New(l10n.T(lang, "publish.artwork_id_not_found", nil))
	}
	return id, nil
}

func fetchCommentThreadTopMsgID(ctx context.Context, username string, postID, commentGroupID int64, lang l10n.Lang) (int64, error) {
	page, err := fetchTelegramWeb(ctx, fmt.Sprintf("/%s/%d?embed=1&discussion=1", username, postID), lang)
	if err != nil {
		return 0, err
	}
	fields := parseHiddenInputs(page)
	peer := fields["peer"]
	if peer == "" {
		return 0, errors.New(l10n.T(lang, "publish.comment_unavailable", nil))
	}
	expectedPrefix := "c" + strings.TrimPrefix(strconv.FormatInt(commentGroupID, 10), "-100") + "_"
	if !strings.HasPrefix(peer, expectedPrefix) {
		return 0, errors.New(l10n.T(lang, "publish.comment_wrong_group", nil))
	}
	top, err := strconv.ParseInt(strings.TrimSpace(fields["top_msg_id"]), 10, 64)
	if err != nil || top <= 0 {
		return 0, errors.New(l10n.T(lang, "publish.comment_unavailable", nil))
	}
	return top, nil
}

func (s *Service) handleCommentFillRequest(ctx context.Context, msg *telegram.Message, req commentFillRequest) error {
	lang := s.lang()
	s.publishMu.Lock()
	channelID, commentGroupID := s.channelID, s.commentGroupID
	s.publishMu.Unlock()
	if commentGroupID == 0 {
		return errors.New(l10n.T(lang, "publish.no_comment_group", nil))
	}
	if g, ok := s.msg.(interface {
		ChatUsername(context.Context, int64) (string, error)
	}); ok && channelID != 0 {
		if name, err := g.ChatUsername(ctx, channelID); err == nil && name != "" && !strings.EqualFold(name, req.channelUsername) {
			return errors.New(l10n.T(lang, "publish.wrong_channel_link", nil))
		}
	}
	artID := req.artworkID
	if artID == 0 {
		var err error
		artID, err = fetchChannelPostArtworkID(ctx, req.channelUsername, req.channelPostID, lang)
		if err != nil {
			return err
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, pickTimeout)
	defer cancel()
	topMsgID, err := fetchCommentThreadTopMsgID(runCtx, req.channelUsername, req.channelPostID, commentGroupID, lang)
	if err != nil {
		return err
	}
	art, err := s.source.GetArtwork(runCtx, artID)
	if err != nil {
		return err
	}
	tempDir, err := os.MkdirTemp("", "pixiv-tagbot-fill-*")
	if err != nil {
		return errors.New(l10n.T(lang, "publish.tempdir_failed", map[string]any{"Err": err.Error()}))
	}
	defer os.RemoveAll(tempDir)
	docs, failed, _ := s.downloadPages(runCtx, tempDir, art, "document")
	if len(docs) == 0 {
		return errors.New(l10n.TPlural(lang, "publish.download_failed", failed, map[string]any{"Count": failed}))
	}
	sent, sendFailed, _, _, _ := s.sendDownloaded(runCtx, commentGroupID, art, config.ResolvedPreset{}, docs, "document", false, topMsgID)
	if sent == 0 {
		return errors.New(l10n.TPlural(lang, "publish.send_original_failed", sendFailed, map[string]any{"Count": sendFailed}))
	}
	s.log.Info("originals backfilled to comment thread", "artwork_id", art.ID, "channel_msg_id", req.channelPostID, "thread_msg_id", topMsgID, "sent", sent, "failed", failed+sendFailed)
	return nil
}
