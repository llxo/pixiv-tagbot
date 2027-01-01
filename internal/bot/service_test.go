package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tele "gopkg.in/telebot.v4"

	"pixiv-tagbot/internal/config"
	"pixiv-tagbot/internal/history"
	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/settings"
)

type albumItemRecord struct {
	Kind     string
	FilePath string
	FileName string
}

type editRecord struct {
	messageID int64
	text      string
	markup    string
}

type sentRecord struct {
	kind     string
	chatID   int64
	caption  string
	fileName string
	filePath string
	replyTo  int64
	items    []albumItemRecord
}

type uploadedFile struct {
	FileName string
	Data     []byte
}

type fakeMessenger struct {
	mu             sync.Mutex
	messages       []string
	messageMarkups []string
	replies        []int64
	sent           []sentRecord
	edits          []editRecord
	answers        []string
	photoHook      func(call int, caption string) error
	docHook        func(call int, fileName string) error
	albumHook      func(call int, caption, kind string) error
	photoCall      int
	docCall        int
	albumCall      int
	nextMsgID      int64
	nextRichID     int64
	richIDs        []int64
}

func (f *fakeMessenger) allocIDLocked() int64 {
	f.nextMsgID++
	return 1000 + f.nextMsgID
}

func (f *fakeMessenger) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		fields, files := parseTelegramRequest(r)
		chatID, _ := strconv.ParseInt(fields["chat_id"], 10, 64)
		replyTo := parseReplyTo(fields)

		writeOK := func(result any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
		}
		writeErr := func(err error) {
			code, desc := telegramError(err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": code, "description": desc})
		}
		msgResult := func(id int64) map[string]any {
			return map[string]any{"message_id": id, "chat": map[string]any{"id": chatID}}
		}
		richHTML := func() string {
			var rich struct {
				HTML string `json:"html"`
			}
			if err := json.Unmarshal([]byte(fields["rich_message"]), &rich); err == nil && rich.HTML != "" {
				return rich.HTML
			}
			return fields["rich_message"]
		}

		switch method {
		case "getChat":
			writeOK(map[string]any{"id": chatID, "username": "yuriyes_channel"})
		case "answerCallbackQuery":
			f.mu.Lock()
			f.answers = append(f.answers, fields["callback_query_id"])
			f.mu.Unlock()
			writeOK(true)
		case "sendMessage":
			text := fields["text"]
			markup := fields["reply_markup"]
			f.mu.Lock()
			f.messages = append(f.messages, text)
			f.messageMarkups = append(f.messageMarkups, markup)
			f.replies = append(f.replies, replyTo)
			id := f.allocIDLocked()
			f.mu.Unlock()
			writeOK(msgResult(id))
		case "sendRichMessage":
			html := richHTML()
			recorded := fields["reply_markup"]
			if recorded == "" {
				recorded = html
			}
			f.mu.Lock()
			f.messages = append(f.messages, html)
			f.messageMarkups = append(f.messageMarkups, recorded)
			f.replies = append(f.replies, replyTo)
			f.nextRichID++
			id := 900000 + f.nextRichID
			f.richIDs = append(f.richIDs, id)
			f.mu.Unlock()
			writeOK(msgResult(id))
		case "editMessageText":
			text := fields["text"]
			if _, ok := fields["rich_message"]; ok {
				text = richHTML()
			}
			msgID, _ := strconv.ParseInt(fields["message_id"], 10, 64)
			markup := fields["reply_markup"]
			f.mu.Lock()
			f.edits = append(f.edits, editRecord{messageID: msgID, text: text, markup: markup})
			f.mu.Unlock()
			writeOK(msgResult(msgID))
		case "sendPhoto":
			caption := fields["caption"]
			fileName := files["photo"].FileName
			f.mu.Lock()
			f.photoCall++
			call := f.photoCall
			hook := f.photoHook
			f.mu.Unlock()
			if hook != nil {
				if err := hook(call, caption); err != nil {
					writeErr(err)
					return
				}
			}
			f.mu.Lock()
			f.sent = append(f.sent, sentRecord{kind: "photo", chatID: chatID, caption: caption, fileName: fileName, replyTo: replyTo})
			id := f.allocIDLocked()
			f.mu.Unlock()
			writeOK(msgResult(id))
		case "sendDocument":
			caption := fields["caption"]
			fileName := files["document"].FileName
			f.mu.Lock()
			f.docCall++
			call := f.docCall
			hook := f.docHook
			f.mu.Unlock()
			if hook != nil {
				if err := hook(call, fileName); err != nil {
					writeErr(err)
					return
				}
			}
			f.mu.Lock()
			f.sent = append(f.sent, sentRecord{kind: "document", chatID: chatID, caption: caption, fileName: fileName, replyTo: replyTo})
			id := f.allocIDLocked()
			f.mu.Unlock()
			writeOK(msgResult(id))
		case "sendMediaGroup":
			var media []struct {
				Type    string `json:"type"`
				Media   string `json:"media"`
				Caption string `json:"caption"`
			}
			_ = json.Unmarshal([]byte(fields["media"]), &media)
			kind := ""
			caption := ""
			if len(media) > 0 {
				kind = media[0].Type
				caption = media[0].Caption
			}
			items := make([]albumItemRecord, len(media))
			for i, m := range media {
				name := strings.TrimPrefix(m.Media, "attach://")
				items[i] = albumItemRecord{Kind: m.Type, FileName: files[name].FileName}
			}
			f.mu.Lock()
			f.albumCall++
			call := f.albumCall
			hook := f.albumHook
			f.mu.Unlock()
			if hook != nil {
				if err := hook(call, caption, kind); err != nil {
					writeErr(err)
					return
				}
			}
			f.mu.Lock()
			f.sent = append(f.sent, sentRecord{kind: "album_" + kind, chatID: chatID, caption: caption, replyTo: replyTo, items: items})
			id := f.allocIDLocked()
			f.mu.Unlock()
			result := make([]map[string]any, len(media))
			for i := range result {
				result[i] = msgResult(id)
			}
			writeOK(result)
		default:
			writeOK(true)
		}
	})
}

func parseTelegramRequest(r *http.Request) (map[string]string, map[string]uploadedFile) {
	fields := map[string]string{}
	files := map[string]uploadedFile{}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			_, _ = io.Copy(io.Discard, r.Body)
			return fields, files
		}
		for k, vs := range r.MultipartForm.Value {
			if len(vs) > 0 {
				fields[k] = vs[0]
			}
		}
		for k, fhs := range r.MultipartForm.File {
			if len(fhs) == 0 {
				continue
			}
			fh := fhs[0]
			file, err := fh.Open()
			if err != nil {
				continue
			}
			data, _ := io.ReadAll(file)
			file.Close()
			files[k] = uploadedFile{FileName: fh.Filename, Data: data}
		}
		return fields, files
	}
	body, _ := io.ReadAll(r.Body)
	var raw map[string]any
	_ = json.Unmarshal(body, &raw)
	for k, v := range raw {
		switch x := v.(type) {
		case string:
			fields[k] = x
		default:
			b, _ := json.Marshal(x)
			fields[k] = string(b)
		}
	}
	return fields, files
}

func parseReplyTo(fields map[string]string) int64 {
	if v := fields["reply_to_message_id"]; v != "" {
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	}
	if v := fields["reply_parameters"]; v != "" {
		var rp struct {
			MessageID int64 `json:"message_id"`
		}
		if json.Unmarshal([]byte(v), &rp) == nil {
			return rp.MessageID
		}
	}
	return 0
}

func telegramError(err error) (int, string) {
	var te *tele.Error
	if errors.As(err, &te) {
		code := te.Code
		if code == 0 {
			code = 400
		}
		desc := te.Description
		if desc == "" {
			desc = te.Message
		}
		return code, desc
	}
	return 400, err.Error()
}

func (f *fakeMessenger) lastRichMessageID() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.richIDs) == 0 {
		return 0
	}
	return f.richIDs[len(f.richIDs)-1]
}

func (f *fakeMessenger) lastMarkup() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messageMarkups) == 0 {
		return ""
	}
	return f.messageMarkups[len(f.messageMarkups)-1]
}

func (f *fakeMessenger) lastEdit() editRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.edits) == 0 {
		return editRecord{}
	}
	return f.edits[len(f.edits)-1]
}

func (f *fakeMessenger) lastMessage() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messages) == 0 {
		return ""
	}
	return f.messages[len(f.messages)-1]
}

func (f *fakeMessenger) records() []sentRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentRecord(nil), f.sent...)
}

type fakeSource struct {
	searchWorks    []model.Artwork
	userWorks      map[int][]model.Artwork
	worksByID      map[int]model.Artwork
	searchErr      error
	userErr        error
	getWorkErr     error
	lastSearchTags []string
	lastSearchArgs struct {
		match    string
		maxPages int
		maxItems int
	}
	userCalls     []int
	lastUserLimit struct{ maxPages, maxItems int }
}

func (f *fakeSource) SearchByTags(ctx context.Context, tags []string, match string, maxPages, maxItems int) ([]model.Artwork, error) {
	f.lastSearchTags = append([]string(nil), tags...)
	f.lastSearchArgs.match = match
	f.lastSearchArgs.maxPages = maxPages
	f.lastSearchArgs.maxItems = maxItems
	if f.searchErr != nil {
		return nil, f.searchErr
	}
	return append([]model.Artwork(nil), f.searchWorks...), nil
}

func (f *fakeSource) UserIllusts(ctx context.Context, authorID, maxPages, maxItems int) ([]model.Artwork, error) {
	f.userCalls = append(f.userCalls, authorID)
	f.lastUserLimit.maxPages = maxPages
	f.lastUserLimit.maxItems = maxItems
	if f.userErr != nil {
		return nil, f.userErr
	}
	return append([]model.Artwork(nil), f.userWorks[authorID]...), nil
}

func (f *fakeSource) GetArtwork(ctx context.Context, id int) (model.Artwork, error) {
	if f.getWorkErr != nil {
		return model.Artwork{}, f.getWorkErr
	}
	a, ok := f.worksByID[id]
	if !ok {
		return model.Artwork{}, errors.New("artwork not found")
	}
	return a, nil
}

type fakeDownloader struct {
	mu        sync.Mutex
	urls      []string
	failURLs  map[string]int
	delay     time.Duration
	active    int
	maxActive int
}

func (f *fakeDownloader) Download(ctx context.Context, rawURL, destPath string) error {
	f.mu.Lock()
	if f.failURLs[rawURL] > 0 {
		f.failURLs[rawURL]--
		f.mu.Unlock()
		return errors.New("download failed")
	}
	f.urls = append(f.urls, rawURL)
	delay := f.delay
	f.active++
	if f.active > f.maxActive {
		f.maxActive = f.active
	}
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	f.mu.Lock()
	f.active--
	f.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(destPath, []byte("data:"+rawURL), 0o644)
}

func makeArt(id int, tags ...string) model.Artwork {
	a := model.Artwork{
		ID:            id,
		Title:         fmt.Sprintf("T%d", id),
		Author:        "Author",
		AuthorID:      5,
		URL:           fmt.Sprintf("https://www.pixiv.net/artworks/%d", id),
		BookmarkCount: 1000,
		ViewCount:     5000,
		Pages: []model.Page{{
			PhotoURL:    fmt.Sprintf("https://img.example/%d_p1.jpg", id),
			OriginalURL: fmt.Sprintf("https://img.example/%d_p1_orig.jpg", id),
		}},
	}
	for _, name := range tags {
		a.Tags = append(a.Tags, model.Tag{Name: name})
	}
	return a
}

type testEnv struct {
	svc        *Service
	tg         *tele.Bot
	handlerErr *error
	cfg        *config.Config
	msg        *fakeMessenger
	src        *fakeSource
	dl         *fakeDownloader
	hist       *history.Store
	settings   *settings.Store
	presets    string
	dir        string
}

func (e *testEnv) handleMessage(msg *tele.Message) error {
	*e.handlerErr = nil
	e.tg.ProcessUpdate(tele.Update{Message: msg})
	return *e.handlerErr
}

func newTestEnv(t *testing.T, cfgJSON string) *testEnv {
	t.Helper()
	dir := t.TempDir()
	presetsPath := filepath.Join(dir, "presets.json")
	if err := os.WriteFile(presetsPath, []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadPresets(presetsPath)
	if err != nil {
		t.Fatalf("LoadPresets: %v", err)
	}
	hist, err := history.Load(filepath.Join(dir, "history.json"))
	if err != nil {
		t.Fatalf("history.Load: %v", err)
	}
	st, err := settings.Load(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("settings.Load: %v", err)
	}
	msg := &fakeMessenger{}
	srv := httptest.NewServer(msg.handler())
	t.Cleanup(srv.Close)
	var handlerErr error
	tg, err := tele.NewBot(tele.Settings{
		URL:         srv.URL,
		Token:       "100:TEST",
		Offline:     true,
		Synchronous: true,
		OnError: func(err error, c tele.Context) {
			handlerErr = err
		},
	})
	if err != nil {
		t.Fatalf("NewBot: %v", err)
	}
	src := &fakeSource{}
	dl := &fakeDownloader{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := NewService(cfg, presetsPath, 100, hist, st, src, tg, dl, logger)
	svc.searchCacheTTL = 0 // deterministic tests; dedicated cache test enables it
	svc.RegisterHandlers(tg, context.Background())
	t.Cleanup(svc.CleanupPendingTemps)
	return &testEnv{svc: svc, tg: tg, handlerErr: &handlerErr, cfg: cfg, msg: msg, src: src, dl: dl, hist: hist, settings: st, presets: presetsPath, dir: dir}
}

func adminMsg(text string) *tele.Message {
	return &tele.Message{
		ID:     1,
		Sender: &tele.User{ID: 100},
		Chat:   &tele.Chat{ID: 100},
		Text:   text,
	}
}

const baseCfg = `{
  "defaults": {"min_bookmarks": 0},
  "presets": {
    "风景": {"description": "风景预设", "tags": ["風景"]}
  }
}`

func TestAuthHelpIdPresets(t *testing.T) {
	env := newTestEnv(t, baseCfg)

	// non-admin ignored
	other := adminMsg("/help")
	other.Sender.ID = 999
	if err := env.handleMessage(other); err != nil {
		t.Fatal(err)
	}
	if len(env.msg.messages) != 0 {
		t.Fatalf("non-admin should be ignored, got %v", env.msg.messages)
	}

	_ = env.handleMessage(adminMsg("/help"))
	if !strings.Contains(env.msg.lastMessage(), "/pick") {
		t.Fatalf("help=%q", env.msg.lastMessage())
	}
	_ = env.handleMessage(adminMsg("/id"))
	if !strings.Contains(env.msg.lastMessage(), "100") {
		t.Fatalf("id=%q", env.msg.lastMessage())
	}
	_ = env.handleMessage(adminMsg("/presets"))
	out := env.msg.lastMessage()
	if !strings.Contains(out, "风景") || !strings.Contains(out, "风景预设") || !strings.Contains(out, "标签: 風景") {
		t.Fatalf("presets=%q", out)
	}
}

func TestPickPhotoModeCaptionHistory(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	ok1 := makeArt(1, "風景")
	badMale := makeArt(2, "風景", "男の子")
	badNSFW := makeArt(3, "風景")
	badNSFW.XRestrict = 1
	env.src.searchWorks = []model.Artwork{ok1, badMale, badNSFW}

	if err := env.handleMessage(adminMsg("/pick @风景")); err != nil {
		t.Fatal(err)
	}
	if len(env.msg.messages) != 1 || len(env.msg.replies) != 1 || env.msg.replies[0] != 1001 {
		t.Fatalf("expected one feedback reply under artwork message: msgs=%v replies=%v", env.msg.messages, env.msg.replies)
	}
	if !strings.Contains(env.msg.messages[0], ">T1<") || !strings.Contains(env.msg.messages[0], "查询: 風景") ||
		!strings.Contains(env.msg.messages[0], "候选: 3 → 过滤: 2 → 可用: 1") || !strings.Contains(env.msg.messages[0], "发送: 1 页") {
		t.Fatalf("unexpected feedback: %q", env.msg.messages[0])
	}
	recs := env.msg.records()
	if len(recs) != 1 || recs[0].kind != "photo" || recs[0].chatID != 100 {
		t.Fatalf("unexpected records: %+v", recs)
	}
	if !strings.Contains(recs[0].caption, "T1") || !strings.Contains(recs[0].caption, "https://www.pixiv.net/artworks/1") {
		t.Fatalf("caption=%q", recs[0].caption)
	}
	if _, ok := env.hist.LastSent(1); !ok {
		t.Fatal("sent artwork should be recorded in history")
	}
	if _, ok := env.hist.LastSent(2); ok {
		t.Fatal("filtered artwork must not be recorded")
	}
	if strings.Join(env.src.lastSearchTags, ",") != "風景" || env.src.lastSearchArgs.match != "and" ||
		env.src.lastSearchArgs.maxPages != 5 || env.src.lastSearchArgs.maxItems != 500 {
		t.Fatalf("unexpected search call: tags=%v args=%+v", env.src.lastSearchTags, env.src.lastSearchArgs)
	}
}

func TestFeedbackShowsPublishedTime(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	art := makeArt(1, "百合")
	art.PublishedAt = time.Date(2026, 11, 10, 7, 19, 0, 0, time.UTC)
	env.src.searchWorks = []model.Artwork{art}
	if err := env.handleMessage(adminMsg("/pick 百合")); err != nil {
		t.Fatal(err)
	}
	got := env.msg.lastMessage()
	if !strings.Contains(got, "<p>发布时间: 2026年11月10日 15:19</p>") || strings.Contains(got, "Pixiv #") {
		t.Fatalf("feedback should show formatted published time: %q", got)
	}
}

func TestPickDocumentModeMultiPageOrderAndCaption(t *testing.T) {
	cfg := `{
	  "defaults": {"min_bookmarks": 0},
	  "presets": {
	    "文档": {"tags": ["風景"], "send": "document", "caption": "{id}-{index}-{pages}-{title}"}
	  }
	}`
	env := newTestEnv(t, cfg)
	art := makeArt(10, "風景")
	art.Pages = []model.Page{
		{PhotoURL: "https://img.example/10_p1.jpg", OriginalURL: "https://img.example/10_p1_orig.jpg"},
		{PhotoURL: "https://img.example/10_p2.png", OriginalURL: "https://img.example/10_p2_orig.png"},
	}
	env.src.searchWorks = []model.Artwork{art}
	if _, err := env.settings.Update(func(st *settings.Settings) error { st.Send = settings.SendDocument; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := env.handleMessage(adminMsg("/pick @文档")); err != nil {
		t.Fatal(err)
	}
	recs := env.msg.records()
	if len(recs) != 1 || recs[0].kind != "album_document" {
		t.Fatalf("multi-page doc mode should send one document album, got %+v", recs)
	}
	if recs[0].caption != "10-1-2-T10" {
		t.Fatalf("album caption=%q", recs[0].caption)
	}
	if len(recs[0].items) != 2 || recs[0].items[0].Kind != "document" || recs[0].items[1].Kind != "document" ||
		recs[0].items[0].FileName != "10_p1.jpg" || recs[0].items[1].FileName != "10_p2.png" {
		t.Fatalf("album items=%+v", recs[0].items)
	}
	if env.msg.albumCall != 1 || env.msg.photoCall != 0 || env.msg.docCall != 0 {
		t.Fatalf("calls album=%d photo=%d doc=%d", env.msg.albumCall, env.msg.photoCall, env.msg.docCall)
	}
	// document mode downloads original URLs, not large/photo URLs
	joined := strings.Join(env.dl.urls, ",")
	if !strings.Contains(joined, "10_p1_orig.jpg") || !strings.Contains(joined, "10_p2_orig.png") || strings.Contains(joined, "10_p1.jpg") {
		t.Fatalf("doc mode downloaded urls=%v", env.dl.urls)
	}
	if len(env.msg.messages) != 1 || !strings.Contains(env.msg.messages[0], "发送: 2 页") {
		t.Fatalf("feedback=%v", env.msg.messages)
	}
	if _, ok := env.hist.LastSent(10); !ok {
		t.Fatal("artwork should be recorded once at least one page sent")
	}
}

func TestDedupeAndOldestFallback(t *testing.T) {
	cfg := `{"defaults":{"min_bookmarks":0,"dedupe_days":30},"presets":{"p":{"tags":["a"]}}}`
	env := newTestEnv(t, cfg)
	a1 := makeArt(1, "a")
	a2 := makeArt(2, "a")
	env.src.searchWorks = []model.Artwork{a1}

	_ = env.handleMessage(adminMsg("/pick @p"))
	// Only sent artwork is recent -> fallback repeats oldest/only recent candidate.
	_ = env.handleMessage(adminMsg("/pick @p"))
	if len(env.msg.records()) != 2 {
		t.Fatalf("fallback repeat should send again, got %d sends", len(env.msg.records()))
	}
	if !strings.Contains(env.msg.lastMessage(), "（重发）") {
		t.Fatalf("fallback repeat feedback should be marked: %q", env.msg.lastMessage())
	}

	// Now add an unseen candidate: eligible pool has 1 >= num 1, must pick it instead of recent a1.
	env.src.searchWorks = []model.Artwork{a1, a2}
	_ = env.handleMessage(adminMsg("/pick @p"))
	recs := env.msg.records()
	last := recs[len(recs)-1]
	if !strings.Contains(last.caption, "T2") {
		t.Fatalf("unseen candidate T2 should be picked, last caption=%q", last.caption)
	}
	if strings.Contains(env.msg.lastMessage(), "（重发）") {
		t.Fatalf("unseen candidate feedback should not be marked: %q", env.msg.lastMessage())
	}
}

func TestEmptyFilteredAndSourceErrorsReplyReasons(t *testing.T) {
	env := newTestEnv(t, baseCfg)

	env.src.searchWorks = nil
	_ = env.handleMessage(adminMsg("/pick @风景"))
	if !strings.Contains(env.msg.lastMessage(), "未找到候选作品") {
		t.Fatalf("empty reply=%q", env.msg.lastMessage())
	}

	env.msg.messages = nil
	env.src.searchWorks = []model.Artwork{makeArt(2, "風景", "男性")}
	_ = env.handleMessage(adminMsg("/pick @风景"))
	if !strings.Contains(env.msg.lastMessage(), "无合格候选") {
		t.Fatalf("filtered reply=%q", env.msg.lastMessage())
	}

	env.msg.messages = nil
	env.src.searchErr = errors.New("boom")
	_ = env.handleMessage(adminMsg("/pick @风景"))
	if !strings.Contains(env.msg.lastMessage(), "抽取失败") || !strings.Contains(env.msg.lastMessage(), "boom") {
		t.Fatalf("error reply=%q", env.msg.lastMessage())
	}

	env.msg.messages = nil
	_ = env.handleMessage(adminMsg("/pick @不存在"))
	if !strings.Contains(env.msg.lastMessage(), "没有预设") {
		t.Fatalf("missing preset reply=%q", env.msg.lastMessage())
	}
	_ = env.handleMessage(adminMsg("/pick @风景 num=0"))
	if !strings.Contains(env.msg.lastMessage(), "参数错误") {
		t.Fatalf("bad override reply=%q", env.msg.lastMessage())
	}
}

func TestPickPhotoTooBigShowsTelegramError(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	env.src.searchWorks = []model.Artwork{makeArt(77, "風景")}
	env.msg.photoHook = func(call int, caption string) error {
		return tele.NewError(400, "Bad Request: file of size 20091753 bytes is too big for a photo; the maximum size is 10485760 bytes")
	}
	if err := env.handleMessage(adminMsg("/pick @风景")); err != nil {
		t.Fatal(err)
	}
	got := env.msg.lastMessage()
	if !strings.Contains(got, "TG 返回:") || !strings.Contains(got, "too big for a photo") || !strings.Contains(got, "未发送图片\nTG 返回:") || !strings.Contains(got, "\n作品链接: https://www.pixiv.net/artworks/77") {
		t.Fatalf("too-big reply=%q", got)
	}
}

type probeDownloader struct {
	fakeDownloader
	size int64
}

func (p *probeDownloader) ContentLength(ctx context.Context, rawURL string) (int64, bool) {
	return p.size, true
}

func TestPickSkipsOversizedPhotoBeforeDownload(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	env.svc.dl = &probeDownloader{size: maxPhotoBytes + 1}
	env.src.searchWorks = []model.Artwork{makeArt(78, "風景")}
	if err := env.handleMessage(adminMsg("/pick @风景")); err != nil {
		t.Fatal(err)
	}
	if len(env.dl.urls) != 0 {
		t.Fatalf("oversized photo should not be downloaded, got %v", env.dl.urls)
	}
	if len(env.msg.records()) != 0 {
		t.Fatalf("oversized photo should not be uploaded: %+v", env.msg.records())
	}
	got := env.msg.lastMessage()
	if !strings.Contains(got, "TG 返回:") || !strings.Contains(got, "file is too big for a photo") || !strings.Contains(got, "未发送图片\nTG 返回:") || !strings.Contains(got, "\n作品链接: https://www.pixiv.net/artworks/78") {
		t.Fatalf("too-big reply=%q", got)
	}
}

func TestSendDownloadedSkipsOversizedPhotoUpload(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	path := filepath.Join(t.TempDir(), "big.jpg")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxPhotoBytes + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	sent, failed, msgID, tooBig, sendErr := env.svc.sendDownloaded(context.Background(), 100, makeArt(88), config.ResolvedPreset{}, []downloadedPage{{path: path, fileName: "88_p1.jpg"}}, "photo", false, 0)
	if sent != 0 || failed != 1 || msgID != 0 || !tooBig || sendErr == nil {
		t.Fatalf("got sent=%d failed=%d msgID=%d tooBig=%v err=%v", sent, failed, msgID, tooBig, sendErr)
	}
	if len(env.msg.records()) != 0 {
		t.Fatalf("oversized photo should not be uploaded: %+v", env.msg.records())
	}
}

func TestPickFailedArtworkDoesNotLoop(t *testing.T) {
	cfg := `{
	  "defaults": {"min_bookmarks": 0, "dedupe_days": 30, "num": 1},
	  "presets": {"百合": {"tags": ["百合"]}}
	}`
	env := newTestEnv(t, cfg)
	now := time.Now()
	if err := env.hist.RecordSent([]int{1}, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := env.hist.RecordSent([]int{2}, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	env.src.searchWorks = []model.Artwork{makeArt(1, "百合"), makeArt(2, "百合")}
	env.msg.photoHook = func(call int, caption string) error {
		if strings.Contains(caption, "T1") {
			return tele.NewError(400, "Bad Request: failed to send message #1 with the error message \"PHOTO_INVALID_DIMENSIONS\"")
		}
		return nil
	}
	if err := env.handleMessage(adminMsg("/pick @百合")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(env.msg.lastMessage(), "TG 返回:") || !strings.Contains(env.msg.lastMessage(), "PHOTO_INVALID_DIMENSIONS") {
		t.Fatalf("first pick should report TG error: %q", env.msg.lastMessage())
	}
	if err := env.handleMessage(adminMsg("/pick @百合")); err != nil {
		t.Fatal(err)
	}
	recs := env.msg.records()
	if len(recs) != 1 || !strings.Contains(recs[0].caption, "T2") {
		t.Fatalf("second pick should skip failed artwork and send T2, records=%+v", recs)
	}
}

func TestPickTagOverrides(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	ok := makeArt(1, "風景", "星空")
	excluded := makeArt(2, "風景", "星空", "漫画")
	missing := makeArt(3, "風景")
	env.src.searchWorks = []model.Artwork{ok, excluded, missing}
	// preset AND tag 風景 + command +星空 -> only artworks with both; -漫画 excludes second.
	_ = env.handleMessage(adminMsg("/pick @风景 +星空 -漫画"))
	recs := env.msg.records()
	if len(recs) != 1 || !strings.Contains(recs[0].caption, "T1") {
		t.Fatalf("overrides produced %+v", recs)
	}
}

func TestPickAuthorOverrideUnionAndFilter(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	a1 := makeArt(1, "風景")
	a2 := makeArt(2, "other")
	env.src.userWorks = map[int][]model.Artwork{
		123: {a1},
		456: {a1, a2},
	}
	_ = env.handleMessage(adminMsg("/pick @风景 author=123,456"))
	if len(env.src.userCalls) != 2 || env.src.userCalls[0] != 123 || env.src.userCalls[1] != 456 {
		t.Fatalf("userCalls=%v", env.src.userCalls)
	}
	// Both fetched, union deduped; include tag 風景 filters a2 -> only a1.
	recs := env.msg.records()
	if len(recs) != 1 || !strings.Contains(recs[0].caption, "T1") {
		t.Fatalf("author override records=%+v", recs)
	}
}

func TestHotReloadSuccessAndFailureKeepsOldConfig(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	last := presetFingerprint(env.presets)

	if err := os.WriteFile(env.presets, []byte(`{"defaults":{"min_bookmarks":0},"presets":{"新预设":{"tags":["新"]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	last = env.svc.presetsChanged(last)
	_ = env.handleMessage(adminMsg("/presets"))
	if !strings.Contains(env.msg.lastMessage(), "新预设") {
		t.Fatalf("new preset missing after hot reload: %q", env.msg.lastMessage())
	}

	if err := os.WriteFile(env.presets, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	last = env.svc.presetsChanged(last)
	// old config still works
	env.src.searchWorks = []model.Artwork{makeArt(1, "新")}
	env.msg.messages = nil
	_ = env.handleMessage(adminMsg("/pick @新预设"))
	if len(env.msg.records()) != 1 {
		t.Fatalf("old preset should still work after failed hot reload")
	}

	if err := os.WriteFile(env.presets, []byte(`{"defaults":{"min_bookmarks":0},"presets":{"修复":{"tags":["新"]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	last = env.svc.presetsChanged(last)
	env.msg.messages = nil
	_ = env.handleMessage(adminMsg("/presets"))
	if !strings.Contains(env.msg.lastMessage(), "修复") {
		t.Fatalf("fixed preset missing after hot reload: %q", env.msg.lastMessage())
	}
}

func TestScheduledTargetPartialFailureAndDedupe(t *testing.T) {
	cfg := `{
	  "defaults": {"min_bookmarks": 0},
	  "presets": {
	    "定时": {"authors": [123], "target_chat_id": 999, "schedule": "1h", "num": 1}
	  }
	}`
	env := newTestEnv(t, cfg)
	art := makeArt(20, "風景")
	art.Pages = []model.Page{
		{PhotoURL: "https://img.example/20_p1.jpg", OriginalURL: "https://img.example/20_p1_orig.jpg"},
		{PhotoURL: "https://img.example/20_p2.jpg", OriginalURL: "https://img.example/20_p2_orig.jpg"},
	}
	env.src.userWorks = map[int][]model.Artwork{123: {art}}
	// page 1 download fails twice (initial + retry) -> skipped; page 2 still sends as single photo.
	env.dl.failURLs = map[string]int{"https://img.example/20_p1_orig.jpg": 2}
	env.svc.runScheduledPreset("定时")
	recs := env.msg.records()
	if len(recs) != 1 || recs[0].chatID != 999 || recs[0].kind != "photo" || !strings.Contains(recs[0].caption, "T20") {
		t.Fatalf("scheduled partial failure records=%+v", recs)
	}
	if env.msg.photoCall != 1 || env.msg.albumCall != 0 {
		t.Fatalf("page1 skipped after retry, page2 single photo: photoCalls=%d albumCalls=%d", env.msg.photoCall, env.msg.albumCall)
	}
	if len(env.msg.messages) != 0 {
		t.Fatalf("scheduled runs must not send feedback messages: %v", env.msg.messages)
	}
	if _, ok := env.hist.LastSent(20); !ok {
		t.Fatal("artwork with at least one sent page must be recorded")
	}

	// With an unseen candidate available, the scheduled run must pick it instead of repeating artwork 20.
	env.src.userWorks[123] = []model.Artwork{art, makeArt(21, "風景")}
	env.msg.photoHook = nil
	env.svc.runScheduledPreset("定时")
	recs = env.msg.records()
	if len(recs) != 2 || !strings.Contains(recs[1].caption, "T21") {
		t.Fatalf("dedupe should pick unseen T21 in scheduled run, records=%+v", recs)
	}
}

func TestScheduledDefaultTargetAndSchedulerLifecycle(t *testing.T) {
	cfg := `{
	  "defaults": {"min_bookmarks": 0},
	  "presets": {
	    "默认目标": {"tags": ["a"], "schedule": "1h"}
	  }
	}`
	env := newTestEnv(t, cfg)
	env.src.searchWorks = []model.Artwork{makeArt(30, "a")}
	env.svc.runScheduledPreset("默认目标")
	recs := env.msg.records()
	if len(recs) != 1 || recs[0].chatID != 100 {
		t.Fatalf("default target should be admin id 100: %+v", recs)
	}

	if err := env.svc.StartScheduler(); err != nil {
		t.Fatalf("StartScheduler: %v", err)
	}
	if n := env.svc.NextScheduledCount(); n != 1 {
		t.Fatalf("scheduled entries=%d want 1", n)
	}
	env.svc.StopScheduler()
	if n := env.svc.NextScheduledCount(); n != 0 {
		t.Fatalf("after stop entries=%d want 0", n)
	}
}
