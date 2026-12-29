package bot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"pixiv-tagbot/internal/caption"
	"pixiv-tagbot/internal/config"
	"pixiv-tagbot/internal/filter"
	"pixiv-tagbot/internal/history"
	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/sampler"
	"pixiv-tagbot/internal/settings"
	"pixiv-tagbot/internal/tagdict"
	"pixiv-tagbot/internal/taglearn"
	"pixiv-tagbot/internal/telegram"
)

// Messenger is the Telegram sending interface used by the service.
type Messenger interface {
	SendMessage(ctx context.Context, chatID int64, text string, replyTo int64) error
	SendMessageMarkup(ctx context.Context, chatID int64, text string, replyTo int64, replyMarkup string) error
	SendRichMessage(ctx context.Context, chatID int64, html string, replyTo int64, replyMarkup string) (int64, error)
	EditMessageText(ctx context.Context, chatID, messageID int64, text, replyMarkup string) error
	EditRichMessageText(ctx context.Context, chatID, messageID int64, html, replyMarkup string) error
	AnswerCallbackQuery(ctx context.Context, callbackID string) error
	SendPhoto(ctx context.Context, chatID int64, photoPath, caption string, replyTo int64) (int64, error)
	SendDocument(ctx context.Context, chatID int64, filePath, fileName, caption string, replyTo int64) (int64, error)
	SendAlbum(ctx context.Context, chatID int64, items []telegram.AlbumItem, caption string, replyTo int64) (int64, error)
	SetMyCommands(ctx context.Context, commands []telegram.BotCommand) error
}

// Source is the Pixiv artwork source interface.
type Source interface {
	SearchByTags(ctx context.Context, tags []string, match string, maxPages, maxItems int) ([]model.Artwork, error)
	UserIllusts(ctx context.Context, authorID, maxPages, maxItems int) ([]model.Artwork, error)
	GetArtwork(ctx context.Context, id int) (model.Artwork, error)
}

// Downloader downloads artwork images.
type Downloader interface {
	Download(ctx context.Context, rawURL, destPath string) error
}

// SegmentedDownloader is optionally implemented by Downloader for large
// originals with HTTP Range support.
type SegmentedDownloader interface {
	DownloadSegmented(ctx context.Context, rawURL, destPath string) error
}

// SizeProber optionally reports remote file size before downloading.
type SizeProber interface {
	ContentLength(ctx context.Context, rawURL string) (int64, bool)
}

const (
	searchBudget           = 30 * time.Second
	pickTimeout            = 10 * time.Minute
	historyRecord          = "failed to record history"
	maxAlbumItems          = 10
	maxPhotoBytes    int64 = 10 * 1024 * 1024
	maxDocumentBytes int64 = 50 * 1024 * 1024
)

// PickResult summarizes one pick/send run.
type PickResult struct {
	Fetched      int
	Filtered     int
	Eligible     int
	Selected     int
	SentArtworks int
	FailedPages  int
	Reason       string
	FailedURL    string
}

// Service implements commands, settings UI, picking, sending and scheduled pushes.
type Service struct {
	adminID     int64
	presetsPath string
	history     *history.Store
	settings    *settings.Store
	source      Source
	msg         Messenger
	dl          Downloader
	log         *slog.Logger
	now         func() time.Time

	cfgMu sync.RWMutex
	cfg   *config.Config

	schedMu      sync.Mutex
	sched        *intervalScheduler
	schedStarted bool

	runMu   sync.Mutex
	running map[string]bool

	reloadMu     sync.Mutex
	watchMu      sync.Mutex
	watchStop    chan struct{}
	watchDone    chan struct{}
	tempMu       sync.Mutex
	tempCleanups map[string]*time.Timer

	lastMu            sync.Mutex
	lastQuery         map[int64]config.ResolvedPreset
	lastQueryPath     string
	feedbackQueries   map[string]config.ResolvedPreset
	feedbackQueryPath string

	pendingMu      sync.Mutex
	pending        map[int64]string
	renameTarget   map[int64]string
	scheduleTarget map[int64]string

	cacheMu        sync.Mutex
	candidateCache map[string]candidateCacheEntry
	searchCacheTTL time.Duration

	publishMu          sync.Mutex
	channelID          int64
	commentGroupID     int64
	publishSeq         int64
	pendingPublish     map[string]*pendingPublish
	pendingComments    map[int64]*pendingComment
	pendingPublishPath string

	tagDictMu   sync.RWMutex
	tagDict     *tagdict.Dict
	tagDictPath string
	learn       *taglearn.Store
}

const searchCacheTTLDefault = 10 * time.Minute
const candidateCacheMaxEntries = 64

type candidateCacheEntry struct {
	works     []model.Artwork
	fetchedAt time.Time
}

// NewService creates the bot service.
func NewService(cfg *config.Config, presetsPath string, adminID int64, hist *history.Store, settingsStore *settings.Store, source Source, msg Messenger, dl Downloader, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	s := &Service{
		adminID:         adminID,
		presetsPath:     presetsPath,
		history:         hist,
		settings:        settingsStore,
		source:          source,
		msg:             msg,
		dl:              dl,
		log:             log,
		now:             time.Now,
		cfg:             cfg,
		running:         make(map[string]bool),
		lastQuery:       make(map[int64]config.ResolvedPreset),
		feedbackQueries: make(map[string]config.ResolvedPreset),
		pending:         make(map[int64]string),
		renameTarget:    make(map[int64]string),
		scheduleTarget:  make(map[int64]string),
		candidateCache:  make(map[string]candidateCacheEntry),
		searchCacheTTL:  searchCacheTTLDefault,
		pendingPublish:  make(map[string]*pendingPublish),
		pendingComments: make(map[int64]*pendingComment),
		tempCleanups:    make(map[string]*time.Timer),
	}
	s.pruneHistory(cfg)
	return s
}

func (s *Service) currentConfig() *config.Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

func (s *Service) pruneHistory(cfg *config.Config) {
	maxDays := 0
	for _, p := range cfg.PresetList() {
		if p.DedupeDays > maxDays {
			maxDays = p.DedupeDays
		}
	}
	if maxDays <= 0 {
		return
	}
	if removed := s.history.Prune(s.now(), maxDays); removed > 0 {
		if err := s.history.Save(); err != nil {
			s.log.Error("failed to save history", "err", err)
		}
	}
}

func escapeHTML(s string) string { return html.EscapeString(s) }

func (s *Service) lang() l10n.Lang {
	return l10n.FromSettings(s.settings.Get().Language)
}

func (s *Service) t(id string) string {
	return l10n.T(s.lang(), id, nil)
}

func (s *Service) tf(id string, data map[string]any) string {
	return l10n.T(s.lang(), id, data)
}

func (s *Service) tn(id string, count int, data map[string]any) string {
	return l10n.TPlural(s.lang(), id, count, data)
}

func (s *Service) reply(ctx context.Context, msg *telegram.Message, text string) error {
	return s.msg.SendMessage(ctx, msg.Chat.ID, text, msg.MessageID)
}

// HandleMessage processes one incoming Telegram message. Non-admin users are ignored.
func (s *Service) HandleMessage(ctx context.Context, msg *telegram.Message) error {
	if msg == nil || msg.From == nil || msg.From.ID != s.adminID {
		return nil
	}
	cmd, ok := ParseCommand(msg.Text)
	if !ok {
		return s.handlePlainText(ctx, msg)
	}
	s.clearPending(msg.Chat.ID)
	switch cmd.Name {
	case "start", "help":
		return s.msg.SendMessageMarkup(ctx, msg.Chat.ID, s.t("help.text"), msg.MessageID, removeKeyboardMarkup())
	case "id":
		return s.reply(ctx, msg, fmt.Sprintf("chat_id: <code>%d</code>", msg.Chat.ID))
	case "presets":
		return s.sendPresetsPanel(ctx, msg.Chat.ID, msg.MessageID, "")
	case "pick":
		return s.handlePick(ctx, msg, cmd.Args)
	case "lang":
		return s.handleLang(ctx, msg, cmd.Args)
	case "save":
		return s.handleSave(ctx, msg, cmd.Args)
	case "schedule":
		return s.handleSchedule(ctx, msg, cmd.Args)
	case "settings":
		return s.sendSettingsPanel(ctx, msg.Chat.ID, msg.MessageID)
	case "cancel":
		return s.reply(ctx, msg, s.t("common.cancelled"))
	case "tagdict":
		return s.handleTagDict(ctx, msg, cmd.Args)
	case "refresh":
		return s.handleRefresh(ctx, msg)
	default:
		return nil
	}
}

func (s *Service) handlePlainText(ctx context.Context, msg *telegram.Message) error {
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return nil
	}
	if req, ok := parseCommentFillRequest(text); ok {
		if err := s.handleCommentFillRequest(ctx, msg, req); err != nil {
			s.log.Error("failed to fill originals", "channel_post", req.channelPostID, "artwork_id", req.artworkID, "err", err)
			if rerr := s.reply(ctx, msg, s.tf("service.fill_failed", map[string]any{"Err": escapeHTML(err.Error())})); rerr != nil {
				s.log.Error("failed to send fill error reply", "err", rerr)
			}
		}
		return nil
	}
	if s.getPending(msg.Chat.ID) == pendingSchedule {
		name, ok := s.getScheduleTarget(msg.Chat.ID)
		if !ok {
			s.clearPending(msg.Chat.ID)
			return s.sendPresetsPanel(ctx, msg.Chat.ID, msg.MessageID, "")
		}
		expr := strings.TrimSpace(text)
		if strings.EqualFold(expr, "off") {
			if err := config.UpdatePresetSchedule(s.presetsPath, name, "", time.Time{}); err != nil {
				return s.reply(ctx, msg, s.tf("service.schedule_cancel_failed", map[string]any{"Err": escapeHTML(err.Error())}))
			}
			s.clearPending(msg.Chat.ID)
			if err := s.reloadPresetsFromDisk(); err != nil {
				return s.reply(ctx, msg, s.tf("service.schedule_cancelled_reload_failed", map[string]any{"Err": escapeHTML(err.Error())}))
			}
			return s.sendPresetsPanel(ctx, msg.Chat.ID, msg.MessageID, s.tf("service.schedule_cancelled", map[string]any{"Name": escapeHTML(name)}))
		}
		interval, err := config.ParseSchedule(expr)
		if err != nil {
			return s.reply(ctx, msg, s.tf("service.schedule_invalid", map[string]any{"Err": escapeHTML(err.Error())}))
		}
		now := s.now()
		if err := config.UpdatePresetSchedule(s.presetsPath, name, expr, now); err != nil {
			return s.reply(ctx, msg, s.tf("service.save_failed", map[string]any{"Err": escapeHTML(err.Error())}))
		}
		s.clearPending(msg.Chat.ID)
		if err := s.reloadPresetsFromDisk(); err != nil {
			return s.reply(ctx, msg, s.tf("service.schedule_saved_reload_failed", map[string]any{"Err": escapeHTML(err.Error())}))
		}
		next := now.In(s.currentConfig().Location()).Add(interval)
		note := s.tf("service.schedule_set", map[string]any{
			"Name": escapeHTML(name),
			"Expr": escapeHTML(expr),
			"Next": next.Format("2006-01-02 15:04"),
		})
		return s.sendPresetsPanel(ctx, msg.Chat.ID, msg.MessageID, note)
	}
	if s.getPending(msg.Chat.ID) == pendingRename {
		oldName, ok := s.getRenameTarget(msg.Chat.ID)
		if !ok {
			s.clearPending(msg.Chat.ID)
			return s.sendPresetsPanel(ctx, msg.Chat.ID, msg.MessageID, "")
		}
		newName := strings.TrimSpace(strings.TrimPrefix(text, "@"))
		if err := config.RenamePreset(s.presetsPath, oldName, newName); err != nil {
			return s.reply(ctx, msg, s.tf("service.rename_failed", map[string]any{"Err": escapeHTML(err.Error())}))
		}
		s.clearPending(msg.Chat.ID)
		if err := s.reloadPresetsFromDisk(); err != nil {
			return s.reply(ctx, msg, s.tf("service.rename_reload_failed", map[string]any{"Err": escapeHTML(err.Error())}))
		}
		note := s.tf("service.renamed", map[string]any{"Old": escapeHTML(oldName), "New": escapeHTML(newName)})
		if oldName == newName {
			note = s.tf("service.rename_unchanged", map[string]any{"Name": escapeHTML(newName)})
		}
		return s.sendPresetsPanel(ctx, msg.Chat.ID, msg.MessageID, note)
	}
	if s.getPending(msg.Chat.ID) == pendingExclude {
		fields := strings.Fields(text)
		if len(fields) == 0 {
			return nil
		}
		if _, err := s.settings.Update(func(st *settings.Settings) error {
			st.ExcludeTags = append(st.ExcludeTags, fields...)
			return nil
		}); err != nil {
			return s.reply(ctx, msg, s.tf("service.settings_save_failed", map[string]any{"Err": escapeHTML(err.Error())}))
		}
		s.clearPending(msg.Chat.ID)
		return s.sendSettingsPanel(ctx, msg.Chat.ID, msg.MessageID)
	}
	switch text {
	case btnSettings:
		return s.sendSettingsPanel(ctx, msg.Chat.ID, msg.MessageID)
	case btnReroll:
		return s.handleReroll(ctx, msg)
	}
	if isRefinementText(text) {
		if _, ok := s.getLastQuery(msg.Chat.ID); ok {
			return s.handleRefinement(ctx, msg)
		}
	}
	// Plain text without a slash is a direct tag query.
	return s.handlePick(ctx, msg, strings.Fields(text))
}

func (s *Service) handleRefresh(ctx context.Context, msg *telegram.Message) error {
	s.cacheMu.Lock()
	n := len(s.candidateCache)
	s.candidateCache = make(map[string]candidateCacheEntry)
	s.cacheMu.Unlock()
	return s.reply(ctx, msg, s.tf("service.cache_cleared", map[string]any{"Count": n}))
}

func cloneResolvedPreset(r config.ResolvedPreset) config.ResolvedPreset {
	cp := r
	cp.Tags = append([]string(nil), r.Tags...)
	cp.Authors = append([]int(nil), r.Authors...)
	cp.ExcludeTags = append([]string(nil), r.ExcludeTags...)
	cp.ExcludeTypes = append([]string(nil), r.ExcludeTypes...)
	return cp
}

func (s *Service) setLastQuery(chatID int64, r config.ResolvedPreset) {
	cp := cloneResolvedPreset(r)
	s.lastMu.Lock()
	s.lastQuery[chatID] = cp
	path := s.lastQueryPath
	snapshot := make(map[int64]config.ResolvedPreset, len(s.lastQuery))
	for id, q := range s.lastQuery {
		snapshot[id] = q
	}
	s.lastMu.Unlock()
	if path != "" {
		if err := writeLastQueries(path, snapshot); err != nil {
			s.log.Error("failed to save last query", "path", path, "err", err)
		}
	}
}

func (s *Service) getLastQuery(chatID int64) (config.ResolvedPreset, bool) {
	s.lastMu.Lock()
	defer s.lastMu.Unlock()
	r, ok := s.lastQuery[chatID]
	return r, ok
}

// applySettings overlays persistent global sending state onto a query preset.
func applySettings(r config.ResolvedPreset, st settings.Settings) config.ResolvedPreset {
	out := r
	out.Send = st.Send
	out.Num = st.Num
	out.NSFW = st.NSFW
	out.ExcludeAI = st.ExcludeAI
	out.MinBookmarks = st.MinBookmarks
	out.Limit = st.Limit
	out.Weight = st.Weight
	merged := append([]string(nil), r.ExcludeTags...)
	seen := make(map[string]struct{}, len(merged)+len(st.ExcludeTags))
	for _, t := range merged {
		if key := filter.NormalizeTag(t); key != "" {
			seen[key] = struct{}{}
		}
	}
	for _, t := range st.ExcludeTags {
		key := filter.NormalizeTag(t)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		merged = append(merged, t)
	}
	out.ExcludeTags = merged
	out.ExcludeTypes = append([]string(nil), st.ExcludeTypes...)
	return out
}

func resolvePickBase(cfg *config.Config, args []string, lang l10n.Lang) (config.ResolvedPreset, []string, error) {
	if len(args) > 0 && strings.HasPrefix(args[0], "@") {
		name := strings.TrimSpace(strings.TrimPrefix(args[0], "@"))
		if name == "" {
			return config.ResolvedPreset{}, nil, errors.New(l10n.T(lang, "service.preset_name_missing", nil))
		}
		r, ok := cfg.ResolvePreset(name)
		if !ok {
			return config.ResolvedPreset{}, nil, errors.New(l10n.T(lang, "service.preset_not_found", map[string]any{"Name": name}))
		}
		return r, args[1:], nil
	}
	return cfg.DefaultPreset("direct"), args, nil
}

func (s *Service) handlePick(ctx context.Context, msg *telegram.Message, args []string) error {
	cfg := s.currentConfig()
	if len(args) == 0 {
		return s.handleReroll(ctx, msg)
	}
	base, rest, err := resolvePickBase(cfg, args, s.lang())
	if err != nil {
		return s.reply(ctx, msg, escapeHTML(err.Error()))
	}
	ov, err := ParseOverridesFor(s.lang(), rest)
	if err != nil {
		return s.reply(ctx, msg, s.tf("service.param_error", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	r := ApplyOverrides(base, ov)
	if err := config.ValidateResolved(r); err != nil {
		if strings.Contains(err.Error(), "tags or authors") {
			return s.reply(ctx, msg, s.t("service.need_query"))
		}
		return s.reply(ctx, msg, s.tf("service.invalid_params", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	s.setLastQuery(msg.Chat.ID, r)
	return s.executePickAndReply(ctx, msg, r, cfg)
}

func (s *Service) handleReroll(ctx context.Context, msg *telegram.Message) error {
	last, ok := s.getFeedbackQuery(msg.Chat.ID, msg.MessageID)
	if !ok {
		last, ok = s.getLastQuery(msg.Chat.ID)
	}
	if !ok {
		return s.reply(ctx, msg, s.t("service.no_last_query"))
	}
	return s.executePickAndReply(ctx, msg, last, s.currentConfig())
}

func (s *Service) executePickAndReply(ctx context.Context, msg *telegram.Message, r config.ResolvedPreset, cfg *config.Config) error {
	eff := applySettings(r, s.settings.Get())
	runCtx, cancel := context.WithTimeout(ctx, pickTimeout)
	defer cancel()
	res, err := s.pickAndSend(runCtx, r, eff, cfg.MaleFilterValue(), msg.Chat.ID, true)
	if err != nil {
		s.log.Error("pick failed", "preset", r.Name, "chat_id", msg.Chat.ID, "err", err)
		return s.reply(ctx, msg, s.tf("service.pick_failed", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	if res.SentArtworks == 0 {
		reason := res.Reason
		if reason == "" {
			reason = s.t("service.send_failed")
		}
		text := s.tf("service.not_sent", map[string]any{"Reason": escapeHTML(reason)})
		if res.FailedURL != "" {
			text += "\n" + s.tf("service.artwork_link", map[string]any{"URL": escapeHTML(res.FailedURL)})
		}
		return s.reply(ctx, msg, text)
	}
	if res.Selected < eff.Num {
		return s.reply(ctx, msg, s.tf("service.partial_selected", map[string]any{"Selected": res.Selected, "Total": eff.Num}))
	}
	return nil
}

func isRefinementText(text string) bool {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return false
	}
	for _, f := range fields {
		if len(f) < 2 || (f[0] != '+' && f[0] != '-') {
			return false
		}
	}
	return true
}

func (s *Service) handleRefinement(ctx context.Context, msg *telegram.Message) error {
	last, ok := s.getLastQuery(msg.Chat.ID)
	if !ok {
		return s.reply(ctx, msg, s.t("service.no_last_query"))
	}
	ov, err := ParseOverridesFor(s.lang(), strings.Fields(msg.Text))
	if err != nil {
		return s.reply(ctx, msg, s.tf("service.param_error", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	r := ApplyOverrides(last, ov)
	if err := config.ValidateResolved(r); err != nil {
		return s.reply(ctx, msg, s.tf("service.invalid_params", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	s.setLastQuery(msg.Chat.ID, r)
	return s.executePickAndReply(ctx, msg, r, s.currentConfig())
}

func (s *Service) handleSave(ctx context.Context, msg *telegram.Message, args []string) error {
	if len(args) > 1 {
		return s.reply(ctx, msg, s.t("service.save_usage"))
	}
	last, ok := s.getLastQuery(msg.Chat.ID)
	if !ok {
		return s.reply(ctx, msg, s.t("service.no_last_query"))
	}
	var name string
	if len(args) == 1 {
		name = strings.TrimPrefix(strings.TrimSpace(args[0]), "@")
	} else {
		name = defaultPresetName(last)
	}
	if name == "" || strings.ContainsAny(name, " \t\r\n@") {
		return s.reply(ctx, msg, s.t("service.invalid_preset_name"))
	}
	cfg := s.currentConfig()
	_, existed := cfg.ResolvePreset(name)
	if err := config.SavePreset(s.presetsPath, name, last, cfg.Caption); err != nil {
		return s.reply(ctx, msg, s.tf("service.save_failed", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	newCfg, err := config.LoadPresets(s.presetsPath)
	if err != nil {
		return s.reply(ctx, msg, s.tf("service.save_reload_failed", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	s.cfgMu.Lock()
	s.cfg = newCfg
	s.cfgMu.Unlock()
	s.pruneHistory(newCfg)
	if err := s.rebuildSchedulerIfStarted(); err != nil {
		return s.reply(ctx, msg, s.tf("service.scheduler_failed", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	id := "service.saved"
	if existed {
		id = "service.updated"
	}
	return s.reply(ctx, msg, s.tf(id, map[string]any{"Name": escapeHTML(name)}))
}

func defaultPresetName(r config.ResolvedPreset) string {
	for _, tag := range r.Tags {
		name := strings.TrimSpace(strings.TrimPrefix(tag, "@"))
		if name != "" && !strings.ContainsAny(name, " \t\r\n@") {
			return name
		}
	}
	if len(r.Authors) > 0 {
		return fmt.Sprintf("author_%d", r.Authors[0])
	}
	return ""
}

func candidateCacheKey(r config.ResolvedPreset) string {
	return fmt.Sprintf("tags=%s|match=%s|authors=%v|pages=%d|items=%d",
		strings.Join(r.Tags, "\x1f"), r.Match, r.Authors, r.MaxPages, r.MaxItems)
}

func cloneWorks(works []model.Artwork) []model.Artwork {
	return append([]model.Artwork(nil), works...)
}

func (s *Service) fetchCandidates(ctx context.Context, r config.ResolvedPreset) ([]model.Artwork, error) {
	key := candidateCacheKey(r)
	now := s.now()
	if s.searchCacheTTL > 0 {
		s.cacheMu.Lock()
		if entry, ok := s.candidateCache[key]; ok && now.Sub(entry.fetchedAt) < s.searchCacheTTL {
			works := cloneWorks(entry.works)
			s.cacheMu.Unlock()
			s.log.Info("using candidate cache", "preset", r.Name, "count", len(works), "age", now.Sub(entry.fetchedAt).Round(time.Millisecond).String())
			return works, nil
		}
		s.cacheMu.Unlock()
	}

	var works []model.Artwork
	var err error
	if len(r.Authors) > 0 {
		seen := make(map[int]bool)
		for _, authorID := range r.Authors {
			var got []model.Artwork
			got, err = s.source.UserIllusts(ctx, authorID, r.MaxPages, r.MaxItems)
			if err != nil {
				break
			}
			for _, w := range got {
				if !seen[w.ID] {
					seen[w.ID] = true
					works = append(works, w)
				}
			}
		}
	} else {
		works, err = s.source.SearchByTags(ctx, r.Tags, r.Match, r.MaxPages, r.MaxItems)
	}
	if err != nil {
		return nil, err
	}

	if s.searchCacheTTL > 0 {
		s.cacheMu.Lock()
		if len(s.candidateCache) >= candidateCacheMaxEntries {
			var oldestKey string
			var oldest time.Time
			for k, e := range s.candidateCache {
				if oldestKey == "" || e.fetchedAt.Before(oldest) {
					oldestKey, oldest = k, e.fetchedAt
				}
			}
			delete(s.candidateCache, oldestKey)
		}
		s.candidateCache[key] = candidateCacheEntry{works: cloneWorks(works), fetchedAt: now}
		s.cacheMu.Unlock()
	}
	return works, nil
}

func (s *Service) pickAndSend(ctx context.Context, query, r config.ResolvedPreset, male filter.MaleFilter, chatID int64, feedback bool) (PickResult, error) {
	r = s.translateQueryTags(r)
	var res PickResult
	s.log.Info("starting pick", "preset", r.Name, "chat_id", chatID, "tags", r.Tags, "authors", r.Authors, "num", r.Num, "send", r.Send, "feedback", feedback)
	fetchCtx, cancel := context.WithTimeout(ctx, searchBudget)
	candidates, err := s.fetchCandidates(fetchCtx, r)
	cancel()
	if err != nil {
		return res, err
	}
	res.Fetched = len(candidates)
	if len(candidates) == 0 {
		res.Reason = s.t("service.reason.no_candidates")
		return res, nil
	}

	opts := filter.Options{
		IncludeTags:  r.Tags,
		Match:        r.Match,
		ExcludeTags:  r.ExcludeTags,
		ExcludeTypes: r.ExcludeTypes,
		NSFW:         r.NSFW,
		ExcludeAI:    r.ExcludeAI,
		MinBookmarks: r.MinBookmarks,
		Limit:        r.Limit,
		Male:         male,
	}
	allowed := make([]model.Artwork, 0, len(candidates))
	for _, a := range candidates {
		if ok, _ := opts.Check(a); ok {
			allowed = append(allowed, a)
		} else {
			res.Filtered++
		}
	}
	if len(allowed) == 0 {
		res.Reason = s.tf("service.reason.all_filtered", map[string]any{"Fetched": res.Fetched})
		return res, nil
	}

	now := s.now()
	eligible, recent := s.history.SplitRecent(allowed, now, r.DedupeDays)
	res.Eligible = len(eligible)
	var selected []model.Artwork
	repeatedIDs := make(map[int]bool)
	if len(eligible) >= r.Num {
		rng := rand.New(rand.NewSource(now.UnixNano()))
		selected = sampler.Pick(eligible, r.Num, r.Weight, rng)
	} else {
		selected = append(selected, eligible...)
		need := r.Num - len(selected)
		if need > len(recent) {
			need = len(recent)
		}
		for _, a := range recent[:need] {
			repeatedIDs[a.ID] = true
		}
		selected = append(selected, recent[:need]...)
	}
	res.Selected = len(selected)
	if len(selected) == 0 {
		res.Reason = s.t("service.reason.no_eligible")
		return res, nil
	}
	s.log.Info("candidates ready", "preset", r.Name, "fetched", res.Fetched, "filtered", res.Filtered, "eligible", res.Eligible, "selected", res.Selected, "ids", artworkIDs(selected))

	tempDir, err := os.MkdirTemp("", "pixiv-tagbot-*")
	if err != nil {
		return res, fmt.Errorf("create temp directory: %w", err)
	}
	if s.publishEnabled() && feedback {
		s.scheduleTempCleanup(tempDir, previewTempTTL)
	} else {
		defer os.RemoveAll(tempDir)
	}

	tooBigURL := ""
	failedURL := ""
	var lastSendErr error
	for _, art := range selected {
		d := s.sendArtwork(ctx, chatID, tempDir, art, r)
		if d.tooBig && tooBigURL == "" {
			tooBigURL = art.URL
		}
		if d.sendErr != nil && lastSendErr == nil {
			lastSendErr = d.sendErr
		}
		res.FailedPages += d.photosFailed + d.docsFailed
		sentAny := d.photosSent+d.docsSent > 0
		if sentAny {
			res.SentArtworks++
			if feedback {
				s.sendFeedback(ctx, chatID, d.firstMsgID, r, art, res, d, s.publishEnabled(), repeatedIDs[art.ID], query)
			}
			if err := s.history.RecordSent([]int{art.ID}, s.now()); err != nil {
				s.log.Error(historyRecord, "id", art.ID, "err", err)
			}
			if s.learn != nil {
				if err := s.learn.RecordTags(art.Tags, s.now()); err != nil {
					s.log.Error("failed to record artwork tag learning", "artwork_id", art.ID, "err", err)
				}
			}
		} else {
			if failedURL == "" {
				failedURL = art.URL
			}
			if err := s.history.RecordSent([]int{art.ID}, s.now()); err != nil {
				s.log.Error(historyRecord, "id", art.ID, "err", err)
			}
		}
		s.log.Info("artwork delivery finished", "preset", r.Name, "artwork_id", art.ID,
			"photo_sent", d.photosSent, "photo_failed", d.photosFailed,
			"doc_sent", d.docsSent, "doc_failed", d.docsFailed)
	}
	if res.SentArtworks == 0 {
		if lastSendErr == nil && tooBigURL != "" {
			lastSendErr = tooBigFileError("photo", 0)
		}
		res.FailedURL = failedURL
		if lastSendErr != nil {
			res.Reason = s.tf("service.reason.telegram_error", map[string]any{"Err": lastSendErr.Error()})
		} else {
			res.Reason = s.tn("service.reason.send_failed_count", res.FailedPages, map[string]any{"Count": res.FailedPages})
		}
	}
	return res, nil
}

type downloadedPage struct {
	path     string
	fileName string
}

type artworkDelivery struct {
	photosSent   int
	photosFailed int
	docsSent     int
	docsFailed   int
	tooBig       bool
	sendErr      error
	firstMsgID   int64
	pages        []downloadedPage
}

func (s *Service) downloadOne(ctx context.Context, rawURL, dest string) error {
	if sd, ok := s.dl.(SegmentedDownloader); ok {
		return sd.DownloadSegmented(ctx, rawURL, dest)
	}
	return s.dl.Download(ctx, rawURL, dest)
}

func retryOnce(fn func() error) error {
	if err := fn(); err == nil {
		return nil
	}
	return fn()
}

func isTooBigError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "too big")
}

func tooBigFileError(kind string, size int64) error {
	target := "photo"
	maxSize := maxPhotoBytes
	if kind == "document" {
		target = "document"
		maxSize = maxDocumentBytes
	}
	desc := fmt.Sprintf("Bad Request: file is too big for a %s; the maximum size is %d bytes", target, maxSize)
	if size > 0 {
		desc = fmt.Sprintf("Bad Request: file of size %d bytes is too big for a %s; the maximum size is %d bytes", size, target, maxSize)
	}
	return &telegram.APIError{Code: 400, Description: desc}
}

func isTimeoutErr(err error) bool {
	var te interface{ Timeout() bool }
	return errors.As(err, &te) && te.Timeout()
}

func artworkIDs(works []model.Artwork) []int {
	ids := make([]int, len(works))
	for i, w := range works {
		ids[i] = w.ID
	}
	return ids
}

func extFromURL(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		switch ext := strings.ToLower(filepath.Ext(u.Path)); ext {
		case ".jpg", ".jpeg", ".png", ".gif", ".webp":
			return ext
		}
	}
	return ".jpg"
}

const downloadConcurrency = 6

type pageDownload struct {
	ok       bool
	tooBig   bool
	path     string
	fileName string
}

// downloadPages downloads all pages of one kind concurrently (up to 6 workers)
// while preserving page order in the result.
func (s *Service) downloadPages(ctx context.Context, tempDir string, art model.Artwork, kind string) ([]downloadedPage, int, bool) {
	if len(art.Pages) == 0 {
		return nil, 0, false
	}
	limit := maxDocumentBytes
	if kind == "photo" {
		limit = maxPhotoBytes
	}
	prober, canProbe := s.dl.(SizeProber)
	results := make([]pageDownload, len(art.Pages))
	var wg sync.WaitGroup
	sem := make(chan struct{}, downloadConcurrency)
	for idx := range art.Pages {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			pg := art.Pages[idx]
			rawURL := strings.TrimSpace(pg.OriginalURL)
			if rawURL == "" {
				s.log.Error("page missing original image URL", "artwork_id", art.ID, "page", idx+1, "kind", kind)
				return
			}
			if canProbe {
				if size, ok := prober.ContentLength(ctx, rawURL); ok && size > limit {
					s.log.Info("page too large; skipping download", "artwork_id", art.ID, "page", idx+1, "kind", kind, "size", size, "limit", limit)
					results[idx] = pageDownload{tooBig: true}
					return
				}
			}
			ext := extFromURL(rawURL)
			dest := filepath.Join(tempDir, fmt.Sprintf("%d_p%d%s", art.ID, idx+1, ext))
			err := s.downloadOne(ctx, rawURL, dest)
			if err != nil && isTimeoutErr(err) {
				s.log.Error("page download timed out; skipping page", "artwork_id", art.ID, "page", idx+1, "kind", kind, "err", err)
				return
			}
			if err != nil {
				s.log.Warn("page download failed; retrying once", "artwork_id", art.ID, "page", idx+1, "kind", kind, "err", err)
				err = s.downloadOne(ctx, rawURL, dest)
			}
			if err != nil {
				s.log.Error("page download failed; skipping page", "artwork_id", art.ID, "page", idx+1, "kind", kind, "err", err)
				return
			}
			s.log.Info("page downloaded", "artwork_id", art.ID, "page", idx+1, "kind", kind)
			results[idx] = pageDownload{
				ok:       true,
				path:     dest,
				fileName: fmt.Sprintf("%d_p%d%s", art.ID, idx+1, ext),
			}
		}(idx)
	}
	wg.Wait()

	pages := make([]downloadedPage, 0, len(art.Pages))
	failed := 0
	tooBig := false
	for _, res := range results {
		if res.ok {
			pages = append(pages, downloadedPage{path: res.path, fileName: res.fileName})
		} else {
			failed++
			if res.tooBig {
				tooBig = true
			}
		}
	}
	return pages, failed, tooBig
}

// sendDownloaded uploads already-downloaded pages in order, grouping up to 10
// items per album; the caption is attached to the first chunk when withCaption.
func (s *Service) sendDownloaded(ctx context.Context, chatID int64, art model.Artwork, r config.ResolvedPreset, pages []downloadedPage, kind string, withCaption bool, replyTo int64) (sentPages, failedPages int, firstMsgID int64, tooBig bool, sendErr error) {
	if len(pages) == 0 {
		return 0, 0, 0, false, nil
	}
	docMode := kind == "document"
	capText := ""
	if withCaption {
		capText = caption.RenderLang(r.Caption, s.lang(), art, 1, len(art.Pages))
	}
	for start := 0; start < len(pages); start += maxAlbumItems {
		end := start + maxAlbumItems
		if end > len(pages) {
			end = len(pages)
		}
		chunk := pages[start:end]
		limit := maxDocumentBytes
		if !docMode {
			limit = maxPhotoBytes
		}
		oversized := false
		var oversizedSize int64
		for _, dp := range chunk {
			if fi, err := os.Stat(dp.path); err == nil && fi.Size() > limit {
				s.log.Info("file too big; skipping upload", "artwork_id", art.ID, "kind", kind, "size", fi.Size(), "limit", limit)
				oversized = true
				oversizedSize = fi.Size()
				break
			}
		}
		if oversized {
			tooBig = true
			if sendErr == nil {
				sendErr = tooBigFileError(kind, oversizedSize)
			}
			failedPages += len(chunk)
			continue
		}
		chunkCaption := ""
		if start == 0 && withCaption {
			chunkCaption = capText
		}
		items := make([]telegram.AlbumItem, len(chunk))
		for i, dp := range chunk {
			items[i] = telegram.AlbumItem{Kind: kind, FilePath: dp.path, FileName: dp.fileName}
		}
		s.log.Info("sending artwork content", "artwork_id", art.ID, "kind", kind, "items", len(chunk), "first_chunk", start == 0)
		var msgID int64
		var chunkErr error
		if len(chunk) == 1 {
			if docMode {
				chunkErr = retryOnce(func() error {
					var e error
					msgID, e = s.msg.SendDocument(ctx, chatID, chunk[0].path, chunk[0].fileName, chunkCaption, replyTo)
					return e
				})
			} else {
				chunkErr = retryOnce(func() error {
					var e error
					msgID, e = s.msg.SendPhoto(ctx, chatID, chunk[0].path, chunkCaption, replyTo)
					return e
				})
			}
		} else {
			chunkErr = retryOnce(func() error {
				var e error
				msgID, e = s.msg.SendAlbum(ctx, chatID, items, chunkCaption, replyTo)
				return e
			})
		}
		if chunkErr != nil {
			s.log.Error("failed to send artwork", "artwork_id", art.ID, "pages", len(chunk), "kind", kind, "err", chunkErr)
			if isTooBigError(chunkErr) {
				tooBig = true
			}
			if sendErr == nil {
				sendErr = chunkErr
			}
			failedPages += len(chunk)
			continue
		}
		sentPages += len(chunk)
		if firstMsgID == 0 && msgID != 0 {
			firstMsgID = msgID
		}
	}
	return sentPages, failedPages, firstMsgID, tooBig, sendErr
}

// sendPass downloads and sends one media kind for an artwork.
func (s *Service) sendPass(ctx context.Context, chatID int64, tempDir string, art model.Artwork, r config.ResolvedPreset, kind string, withCaption bool) (sentPages, failedPages int, firstMsgID int64, pages []downloadedPage, tooBig bool, sendErr error) {
	pages, dlFailed, dlTooBig := s.downloadPages(ctx, tempDir, art, kind)
	sent, sendFailed, msgID, tooBig, sendErr := s.sendDownloaded(ctx, chatID, art, r, pages, kind, withCaption, 0)
	return sent, dlFailed + sendFailed, msgID, pages, dlTooBig || tooBig, sendErr
}

// sendArtwork sends one artwork as a channel-post unit according to the
// persistent send mode: photo album, document album, or both.
// In both mode the photo and document download pools run concurrently while
// uploads still happen photo-first, then documents without caption.
func (s *Service) sendArtwork(ctx context.Context, chatID int64, tempDir string, art model.Artwork, r config.ResolvedPreset) artworkDelivery {
	s.log.Info("processing artwork", "artwork_id", art.ID, "pages", len(art.Pages), "send", r.Send)
	var d artworkDelivery
	switch r.Send {
	case settings.SendDocument:
		d.docsSent, d.docsFailed, d.firstMsgID, d.pages, d.tooBig, d.sendErr = s.sendPass(ctx, chatID, tempDir, art, r, "document", true)
	case settings.SendBoth:
		pages, dlFailed, dlTooBig := s.downloadPages(ctx, tempDir, art, "document")
		d.pages = pages
		ps, pf, pmsg, photoTooBig, photoErr := s.sendDownloaded(ctx, chatID, art, r, pages, "photo", true, 0)
		ds, df, dmsg, docTooBig, docErr := s.sendDownloaded(ctx, chatID, art, r, pages, "document", false, 0)
		d.photosSent, d.photosFailed, d.firstMsgID = ps, dlFailed+pf, pmsg
		d.docsSent, d.docsFailed = ds, dlFailed+df
		d.tooBig = dlTooBig || photoTooBig || docTooBig
		d.sendErr = photoErr
		if d.sendErr == nil {
			d.sendErr = docErr
		}
		if d.firstMsgID == 0 {
			d.firstMsgID = dmsg
		}
	default:
		d.photosSent, d.photosFailed, d.firstMsgID, d.pages, d.tooBig, d.sendErr = s.sendPass(ctx, chatID, tempDir, art, r, "photo", true)
	}
	return d
}

func querySummary(lang l10n.Lang, r config.ResolvedPreset) string {
	var parts []string
	if len(r.Tags) > 0 {
		sep := " "
		if r.Match == filter.MatchOr {
			sep = " | "
		}
		parts = append(parts, strings.Join(r.Tags, sep))
	}
	if len(r.Authors) > 0 {
		ids := make([]string, len(r.Authors))
		for i, id := range r.Authors {
			ids[i] = fmt.Sprintf("%d", id)
		}
		parts = append(parts, "author="+strings.Join(ids, ","))
	}
	if len(parts) == 0 {
		return l10n.T(lang, "query.none", nil)
	}
	return strings.Join(parts, " ")
}

func (d artworkDelivery) summary(send string, lang l10n.Lang) string {
	switch send {
	case settings.SendBoth:
		line := l10n.T(lang, "service.delivery.both", map[string]any{"Photos": d.photosSent, "Docs": d.docsSent})
		if d.photosFailed+d.docsFailed > 0 {
			line += l10n.T(lang, "service.delivery.both_failed", map[string]any{"Photos": d.photosFailed, "Docs": d.docsFailed})
		}
		return line
	case settings.SendDocument:
		line := l10n.TPlural(lang, "service.delivery.pages", d.docsSent, map[string]any{"Count": d.docsSent})
		if d.docsFailed > 0 {
			line += l10n.TPlural(lang, "service.delivery.pages_failed", d.docsFailed, map[string]any{"Count": d.docsFailed})
		}
		return line
	default:
		line := l10n.TPlural(lang, "service.delivery.pages", d.photosSent, map[string]any{"Count": d.photosSent})
		if d.photosFailed > 0 {
			line += l10n.TPlural(lang, "service.delivery.pages_failed", d.photosFailed, map[string]any{"Count": d.photosFailed})
		}
		return line
	}
}

// sendFeedback replies under the first album/message of a manually picked
// artwork with query parameters, candidate counts and delivery result, plus
// quick buttons for rerolling and opening settings.
func artworkTypeLabel(t string, lang l10n.Lang) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "illust":
		return l10n.T(lang, "service.type.illust", nil)
	case "manga":
		return l10n.T(lang, "service.type.manga", nil)
	case "ugoira":
		return l10n.T(lang, "service.type.ugoira", nil)
	case "":
		return l10n.T(lang, "service.type.unknown", nil)
	default:
		return t
	}
}

func artworkTagsText(tags []model.Tag, lang l10n.Lang) string {
	names := make([]string, 0, len(tags))
	for _, t := range tags {
		if name := strings.TrimSpace(t.Name); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return l10n.T(lang, "common.none", nil)
	}
	return strings.Join(names, ", ")
}

func (s *Service) sendFeedback(ctx context.Context, chatID, replyTo int64, r config.ResolvedPreset, art model.Artwork, res PickResult, d artworkDelivery, approve, repeated bool, query config.ResolvedPreset) {
	lang := s.lang()
	body := renderFeedbackBody(lang, art, r, res, d, repeated)
	token := ""
	if approve {
		token = s.registerPendingPublish(chatID, art, r, body, d.pages)
	}
	msgID, err := s.msg.SendRichMessage(ctx, chatID, renderFeedbackWithStatus(lang, body, "", token, art.URL, false), replyTo, "")
	if err != nil {
		s.log.Error("failed to send feedback", "artwork_id", art.ID, "err", err)
		return
	}
	if msgID > 0 {
		s.setFeedbackQuery(chatID, msgID, query)
	}
}

func (s *Service) runScheduledPreset(name string) {
	s.runMu.Lock()
	if s.running[name] {
		s.runMu.Unlock()
		s.log.Warn("previous scheduled run still active; skipping", "preset", name)
		return
	}
	s.running[name] = true
	s.runMu.Unlock()
	defer func() {
		s.runMu.Lock()
		delete(s.running, name)
		s.runMu.Unlock()
	}()

	cfg := s.currentConfig()
	r, ok := cfg.ResolvePreset(name)
	if !ok {
		s.log.Warn("preset no longer exists; skipping scheduled run", "preset", name)
		return
	}
	eff := applySettings(r, s.settings.Get())
	target := r.TargetChatID
	if target == 0 {
		target = s.adminID
	}
	feedback := false
	if s.publishEnabled() {
		target = s.adminID
		feedback = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), pickTimeout)
	defer cancel()
	res, err := s.pickAndSend(ctx, r, eff, cfg.MaleFilterValue(), target, feedback)
	if err != nil {
		s.log.Error("scheduled pick failed", "preset", name, "err", err)
		return
	}
	if res.SentArtworks == 0 {
		s.log.Info("scheduled run sent no images", "preset", name, "reason", res.Reason, "url", res.FailedURL)
		return
	}
	s.log.Info("scheduled push finished", "preset", name, "chat_id", target, "artworks", res.SentArtworks, "failed_pages", res.FailedPages)
}
