package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tele "gopkg.in/telebot.v4"

	"pixiv-tagbot/internal/model"
)

func TestPublishFlowPreviewApproveAndComments(t *testing.T) {
	const (
		adminChat   int64 = 100
		channelID   int64 = -100999
		commentGrp  int64 = -100888
		channelMsg  int64 = 1002 // preview photo=1001, channel photo=1002
		forwardRoot int64 = 777
	)
	env := newTestEnv(t, `{"defaults":{"dedupe_days":0,"num":1},"presets":{}}`)
	env.svc.SetPublishTargets(channelID, commentGrp)
	env.src.searchWorks = []model.Artwork{makeArt(1, "百合")}
	ctx := context.Background()

	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 百合")); err != nil {
		t.Fatal(err)
	}
	recs := env.msg.records()
	if len(recs) != 1 || recs[0].chatID != adminChat || recs[0].kind != "photo" {
		t.Fatalf("preview should only go to admin before approval: %+v", recs)
	}
	if got := len(env.dl.urls); got != 1 {
		t.Fatalf("preview should download original once, got %v", env.dl.urls)
	}

	approveData := ""
	if m := regexp.MustCompile(`data="(pub:[^"]+)"`).FindStringSubmatch(env.msg.lastMessage()); len(m) > 1 {
		approveData = m[1]
	}
	if approveData == "" || !strings.Contains(env.msg.lastMessage(), "<tg-button-row") || !strings.Contains(env.msg.lastMessage(), `data="pick:again"`) {
		t.Fatalf("feedback rich message missing publish/reroll buttons: %s", env.msg.lastMessage())
	}

	token := strings.TrimPrefix(approveData, "pub:")
	env.svc.publishMu.Lock()
	pending := env.svc.pendingPublish[token]
	env.svc.publishMu.Unlock()
	if pending == nil || len(pending.pages) == 0 {
		t.Fatal("pending publish missing preview pages")
	}
	previewPath := pending.pages[0].path
	cq := &tele.Callback{
		ID:      "cb1",
		Sender:  &tele.User{ID: adminChat},
		Message: &tele.Message{ID: 500, Chat: &tele.Chat{ID: adminChat}},
		Data:    approveData,
	}
	if err := env.svc.HandleCallbackQuery(ctx, cq); err != nil {
		t.Fatal(err)
	}
	recs = env.msg.records()
	if len(recs) != 2 || recs[1].chatID != channelID || recs[1].kind != "photo" || !strings.Contains(recs[1].caption, "T1") {
		t.Fatalf("approval should send photo preview to channel: %+v", recs)
	}
	for _, rec := range recs {
		if rec.chatID == commentGrp {
			t.Fatalf("originals must wait for the discussion auto-forward: %+v", rec)
		}
	}
	if got := len(env.dl.urls); got != 1 {
		t.Fatalf("publish should reuse preview download without downloading again, got %v", env.dl.urls)
	}
	if _, err := os.Stat(previewPath); !os.IsNotExist(err) {
		t.Fatalf("preview file should be moved away, stat err=%v", err)
	}
	env.svc.publishMu.Lock()
	pc := env.svc.pendingComments[channelMsg]
	env.svc.publishMu.Unlock()
	if pc == nil || len(pc.docs) == 0 {
		t.Fatal("approved publish should queue original documents for comments")
	}
	if pc.docs[0].path == previewPath {
		t.Fatalf("publish should move preview file into its own temp dir: %q", pc.docs[0].path)
	}
	if _, err := os.Stat(pc.docs[0].path); err != nil {
		t.Fatalf("moved original should exist: %v", err)
	}

	// Telegram auto-forwards the channel post into the linked discussion group.
	fwd := &tele.Message{
		ID:               int(forwardRoot),
		Chat:             &tele.Chat{ID: commentGrp, Type: tele.ChatSuperGroup},
		AutomaticForward: true,
		Origin:           &tele.MessageOrigin{Type: "channel", MessageID: int(channelMsg)},
	}
	if err := env.svc.HandleDiscussionForward(ctx, fwd); err != nil {
		t.Fatal(err)
	}
	recs = env.msg.records()
	if len(recs) != 3 {
		t.Fatalf("expected original document in comments, got %+v", recs)
	}
	comment := recs[2]
	if comment.chatID != commentGrp || comment.kind != "document" || comment.replyTo != forwardRoot || comment.caption != "" {
		t.Fatalf("original should reply into the comment thread: %+v", comment)
	}
	if got := len(env.dl.urls); got != 1 {
		t.Fatalf("comment should reuse channel download, got %v", env.dl.urls)
	}
	if recs[1].fileName != comment.fileName {
		t.Fatalf("comment should upload the same downloaded file: channel=%q comment=%q", recs[1].fileName, comment.fileName)
	}
	if edit := env.msg.lastEdit(); !strings.Contains(edit.text, `data="pub:sent"`) || !strings.Contains(edit.text, "发送成功</tg-button>") || strings.Contains(edit.text, `type="disabled"`) {
		t.Fatalf("successful publish should show normal 已发送 button: %q", edit.text)
	}

	// A second tap after completion must not post again.
	if err := env.svc.HandleCallbackQuery(ctx, cq); err != nil {
		t.Fatal(err)
	}
	if got := len(env.msg.records()); got != 3 {
		t.Fatalf("duplicate approval should not resend, records=%d", got)
	}
}

func TestParseCommentFillRequest(t *testing.T) {
	cases := []struct {
		text string
		ok   bool
		user string
		post int64
		art  int
	}{
		{"https://t.me/yuriyes_channel/25 https://www.pixiv.net/artworks/151779024", true, "yuriyes_channel", 25, 151779024},
		{"https://t.me/yuriyes_channel/25 151779024", true, "yuriyes_channel", 25, 151779024},
		{"https://t.me/yuriyes_channel/25", true, "yuriyes_channel", 25, 0},
		{"https://www.pixiv.net/artworks/151779024", false, "", 0, 0},
	}
	for _, tc := range cases {
		got, ok := parseCommentFillRequest(tc.text)
		if ok != tc.ok {
			t.Fatalf("%q: ok=%v want %v", tc.text, ok, tc.ok)
		}
		if !ok {
			continue
		}
		if got.channelUsername != tc.user || got.channelPostID != tc.post || got.artworkID != tc.art {
			t.Fatalf("%q: got %+v", tc.text, got)
		}
	}
}

func TestFillCommentFromChannelLink(t *testing.T) {
	const (
		channelID  int64 = -1006069870798
		commentGrp int64 = -1005807051798
		topMsgID   int64 = 41
		artID            = 151779024
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/yuriyes_channel/25" && r.URL.Query().Get("discussion") == "1":
			w.Write([]byte(`<form><input type="hidden" name="peer" value="c5807051798_1" /><input type="hidden" name="top_msg_id" value="41" /></form>`))
		case r.URL.Path == "/yuriyes_channel/25":
			w.Write([]byte(`<div class="tgme_widget_message_text"><a href="https://www.pixiv.net/artworks/151779024">x</a></div>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldBase := telegramWebBaseURL
	telegramWebBaseURL = srv.URL
	defer func() { telegramWebBaseURL = oldBase }()

	env := newTestEnv(t, `{"defaults":{"dedupe_days":0,"num":1},"presets":{}}`)
	env.svc.SetPublishTargets(channelID, commentGrp)
	env.src.worksByID = map[int]model.Artwork{artID: makeArt(artID, "百合")}
	ctx := context.Background()
	if err := env.svc.HandleMessage(ctx, adminMsg("https://t.me/yuriyes_channel/25")); err != nil {
		t.Fatal(err)
	}
	recs := env.msg.records()
	if len(recs) != 1 {
		t.Fatalf("expected one comment document, got %+v", recs)
	}
	rec := recs[0]
	if rec.chatID != commentGrp || rec.kind != "document" || rec.replyTo != topMsgID || rec.caption != "" {
		t.Fatalf("unexpected fill record: %+v", rec)
	}
}

func TestPublishFallsBackWhenPreviewTempCleaned(t *testing.T) {
	const (
		adminChat  int64 = 100
		channelID  int64 = -100999
		commentGrp int64 = -100888
	)
	env := newTestEnv(t, `{"defaults":{"dedupe_days":0,"num":1},"presets":{}}`)
	env.svc.SetPublishTargets(channelID, commentGrp)
	env.src.searchWorks = []model.Artwork{makeArt(2, "百合")}
	ctx := context.Background()
	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 百合")); err != nil {
		t.Fatal(err)
	}
	recs := env.msg.records()
	if len(recs) != 1 || len(env.dl.urls) != 1 {
		t.Fatalf("preview downloads=%v recs=%+v", env.dl.urls, recs)
	}
	approveData := ""
	if m := regexp.MustCompile(`data="(pub:[^"]+)"`).FindStringSubmatch(env.msg.lastMessage()); len(m) > 1 {
		approveData = m[1]
	}
	if approveData == "" {
		t.Fatalf("approve button missing: %s", env.msg.lastMessage())
	}
	token := strings.TrimPrefix(approveData, "pub:")
	env.svc.publishMu.Lock()
	pending := env.svc.pendingPublish[token]
	env.svc.publishMu.Unlock()
	if pending == nil || len(pending.pages) == 0 {
		t.Fatal("pending publish missing preview pages")
	}
	if err := os.RemoveAll(filepath.Dir(pending.pages[0].path)); err != nil {
		t.Fatal(err)
	}
	cq := &tele.Callback{
		ID:      "cb-cleaned",
		Sender:  &tele.User{ID: adminChat},
		Message: &tele.Message{ID: 500, Chat: &tele.Chat{ID: adminChat}},
		Data:    approveData,
	}
	if err := env.svc.HandleCallbackQuery(ctx, cq); err != nil {
		t.Fatal(err)
	}
	recs = env.msg.records()
	if len(recs) != 2 || recs[1].chatID != channelID {
		t.Fatalf("publish after cleanup records=%+v", recs)
	}
	if got := len(env.dl.urls); got != 2 {
		t.Fatalf("cleaned preview should trigger one new download, got %v", env.dl.urls)
	}
}

func TestPendingPublishSurvivesRestart(t *testing.T) {
	const (
		adminChat  int64 = 100
		channelID  int64 = -100999
		commentGrp int64 = -100888
	)
	env := newTestEnv(t, `{"defaults":{"dedupe_days":0,"num":1},"presets":{}}`)
	env.svc.SetPublishTargets(channelID, commentGrp)
	pendingPath := filepath.Join(env.dir, "tagbot_pending_publish.json")
	if err := env.svc.LoadPendingPublish(pendingPath); err != nil {
		t.Fatal(err)
	}
	env.src.searchWorks = []model.Artwork{makeArt(3, "百合")}
	ctx := context.Background()
	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 百合")); err != nil {
		t.Fatal(err)
	}
	approveData := ""
	if m := regexp.MustCompile(`data="(pub:[^"]+)"`).FindStringSubmatch(env.msg.lastMessage()); len(m) > 1 {
		approveData = m[1]
	}
	if approveData == "" {
		t.Fatalf("approve button missing: %s", env.msg.lastMessage())
	}
	// Graceful shutdown removes preview temp dirs; restart must still publish.
	env.svc.CleanupPendingTemps()

	fresh := newTestEnv(t, `{"defaults":{"dedupe_days":0,"num":1},"presets":{}}`)
	fresh.svc.SetPublishTargets(channelID, commentGrp)
	if err := fresh.svc.LoadPendingPublish(pendingPath); err != nil {
		t.Fatal(err)
	}
	cq := &tele.Callback{
		ID:      "cb-restart",
		Sender:  &tele.User{ID: adminChat},
		Message: &tele.Message{ID: 500, Chat: &tele.Chat{ID: adminChat}},
		Data:    approveData,
	}
	if err := fresh.svc.HandleCallbackQuery(ctx, cq); err != nil {
		t.Fatal(err)
	}
	recs := fresh.msg.records()
	if len(recs) != 1 || recs[0].chatID != channelID || recs[0].kind != "photo" {
		t.Fatalf("publish after restart records=%+v", recs)
	}
	if edit := fresh.msg.lastEdit(); !strings.Contains(edit.text, `data="pub:sent"`) || strings.Contains(edit.text, "已过期") {
		t.Fatalf("publish after restart edit=%q", edit.text)
	}
	if got := len(fresh.dl.urls); got != 1 {
		t.Fatalf("missing preview files should trigger one new download, got %v", fresh.dl.urls)
	}
	data, err := os.ReadFile(pendingPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Items map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Items) != 0 {
		t.Fatalf("successful publish should remove pending item: %s", string(data))
	}
}

func TestPreviewTempCleanupTimer(t *testing.T) {
	env := newTestEnv(t, directCfg)
	dir, err := os.MkdirTemp("", "pixiv-tagbot-cleanup-test-*")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.svc.scheduleTempCleanup(dir, 10*time.Millisecond)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("scheduled temp cleanup did not remove dir")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
