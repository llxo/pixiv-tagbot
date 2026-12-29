package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/settings"
	"pixiv-tagbot/internal/telegram"
)

func adminCallback(data string) *telegram.CallbackQuery {
	return &telegram.CallbackQuery{
		ID:      "cb-" + data,
		From:    &telegram.User{ID: 100},
		Message: &telegram.Message{MessageID: 50, Chat: telegram.Chat{ID: 100, Type: "private"}},
		Data:    data,
	}
}

func TestPersistentKeyboardAndSettingsPanel(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()

	_ = env.svc.HandleMessage(ctx, adminMsg("/start"))
	mk := env.msg.lastMarkup()
	if !strings.Contains(mk, `"remove_keyboard":true`) {
		t.Fatalf("/start should remove legacy keyboard: markup=%q", mk)
	}

	_ = env.svc.HandleMessage(ctx, adminMsg("/settings"))
	if !strings.Contains(env.msg.lastMessage(), "发送格式") || !strings.Contains(env.msg.lastMessage(), "普通图") {
		t.Fatalf("settings text=%q", env.msg.lastMessage())
	}
	panelMk := env.msg.lastMarkup()
	for _, want := range []string{"set:send:photo", "set:send:document", "set:send:both", "set:num:1", "set:nsfw:off", "set:type:illust", "set:type:all", "✅ 仅插画", "set:min:50", "set:min:100", "set:min:300", "set:min:500", "set:min:1000", "set:min:0", "set:limit:3", "set:limit:5", "set:limit:10", "set:limit:0", "set:weight:bookmarks", "set:exadd", "set:close"} {
		if !strings.Contains(panelMk, want) {
			t.Fatalf("panel markup missing %q: %s", want, panelMk)
		}
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg(btnSettings))
	if !strings.Contains(env.msg.lastMessage(), "发送格式") || !strings.Contains(env.msg.lastMarkup(), "set:send:both") {
		t.Fatalf("settings button text=%q markup=%q", env.msg.lastMessage(), env.msg.lastMarkup())
	}
}

func TestSettingsCallbacksUpdatePersist(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	cases := []struct {
		data  string
		check func(settings.Settings) bool
	}{
		{"set:send:both", func(s settings.Settings) bool { return s.Send == settings.SendBoth }},
		{"set:num:3", func(s settings.Settings) bool { return s.Num == 3 }},
		{"set:nsfw:r18", func(s settings.Settings) bool { return s.NSFW == "r18" }},
		{"set:ai:allow", func(s settings.Settings) bool { return !s.ExcludeAI }},
		{"set:min:1000", func(s settings.Settings) bool { return s.MinBookmarks == 1000 }},
		{"set:limit:5", func(s settings.Settings) bool { return s.Limit == 5 }},
		{"set:weight:views", func(s settings.Settings) bool { return s.Weight == "views" }},
		{"set:type:all", func(s settings.Settings) bool { return len(s.ExcludeTypes) == 0 }},
		{"set:type:illust", func(s settings.Settings) bool {
			return len(s.ExcludeTypes) == 1 && s.ExcludeTypes[0] == "manga"
		}},
	}
	for _, tc := range cases {
		cq := adminCallback(tc.data)
		if err := env.svc.HandleCallbackQuery(ctx, cq); err != nil {
			t.Fatalf("%s: %v", tc.data, err)
		}
		if got := env.settings.Get(); !tc.check(got) {
			t.Fatalf("%s did not update settings: %+v", tc.data, got)
		}
		edit := env.msg.lastEdit()
		if edit.messageID != 50 || edit.text == "" || edit.markup == "" {
			t.Fatalf("%s edit=%+v", tc.data, edit)
		}
		if env.msg.answers[len(env.msg.answers)-1] != cq.ID {
			t.Fatalf("%s callback not answered: %v", tc.data, env.msg.answers)
		}
	}
	if edit := env.msg.lastEdit(); !strings.Contains(edit.markup, "✅ 同时发") ||
		!strings.Contains(edit.markup, "✅ 3") || !strings.Contains(edit.text, "同时发") {
		t.Fatalf("panel not refreshed with state: text=%q markup=%q", edit.text, edit.markup)
	}
	raw, err := os.ReadFile(filepath.Join(env.dir, "settings.json"))
	if err != nil || !strings.Contains(string(raw), `"both"`) || !strings.Contains(string(raw), `"views"`) || !strings.Contains(string(raw), `"exclude_ai": false`) {
		t.Fatalf("settings file not persisted: err=%v raw=%s", err, raw)
	}
	loaded, err := settings.Load(filepath.Join(env.dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Get(); got.Send != settings.SendBoth || got.Num != 3 || got.NSFW != "r18" || got.ExcludeAI || got.MinBookmarks != 1000 || got.Limit != 5 || got.Weight != "views" || len(got.ExcludeTypes) != 1 || got.ExcludeTypes[0] != "manga" {
		t.Fatalf("reloaded settings=%+v", got)
	}

	bad := adminCallback("set:num:5")
	bad.From.ID = 999
	answersBefore := len(env.msg.answers)
	if err := env.svc.HandleCallbackQuery(ctx, bad); err != nil {
		t.Fatal(err)
	}
	if env.settings.Get().Num != 3 || len(env.msg.answers) != answersBefore {
		t.Fatal("non-admin callback must be ignored")
	}

	clearMsgs(env)
	_ = env.svc.HandleCallbackQuery(ctx, adminCallback("set:close"))
	if edit := env.msg.lastEdit(); !strings.Contains(edit.text, "已保存") || edit.markup != "" {
		t.Fatalf("close edit=%+v", edit)
	}
}

func TestSettingsExcludeTagsAddRemoveAndApply(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	if err := env.svc.HandleCallbackQuery(ctx, adminCallback("set:exadd")); err != nil {
		t.Fatal(err)
	}
	if edit := env.msg.lastEdit(); !strings.Contains(edit.text, "排除的标签") || !strings.Contains(edit.markup, "set:cancel") {
		t.Fatalf("exadd prompt=%+v", edit)
	}
	if err := env.svc.HandleMessage(ctx, adminMsg("漫画 guro")); err != nil {
		t.Fatal(err)
	}
	if got := env.settings.Get(); len(got.ExcludeTags) != 2 || got.ExcludeTags[0] != "漫画" || got.ExcludeTags[1] != "guro" {
		t.Fatalf("exclude tags=%v", got.ExcludeTags)
	}
	if !strings.Contains(env.msg.lastMessage(), "漫画 / guro") || !strings.Contains(env.msg.lastMarkup(), "set:exdel:0") {
		t.Fatalf("panel after add: msg=%q markup=%q", env.msg.lastMessage(), env.msg.lastMarkup())
	}

	a1 := makeArt(1, "百合")
	a2 := makeArt(2, "百合", "漫画")
	env.src.searchWorks = []model.Artwork{a1, a2}
	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))
	recs := env.msg.records()
	if len(recs) != 1 {
		t.Fatalf("default exclude not applied: recs=%+v", recs)
	}
	if !strings.Contains(env.msg.lastMessage(), "排除: 漫画, guro") {
		t.Fatalf("feedback should show effective excludes: %q", env.msg.lastMessage())
	}

	if err := env.svc.HandleCallbackQuery(ctx, adminCallback("set:exdel:0")); err != nil {
		t.Fatal(err)
	}
	if got := env.settings.Get(); len(got.ExcludeTags) != 1 || got.ExcludeTags[0] != "guro" {
		t.Fatalf("after delete exclude=%v", got.ExcludeTags)
	}
	_ = env.svc.HandleCallbackQuery(ctx, adminCallback("set:exadd"))
	_ = env.svc.HandleCallbackQuery(ctx, adminCallback("set:cancel"))
	if env.svc.getPending(100) != "" {
		t.Fatal("cancel should clear pending input")
	}
	if edit := env.msg.lastEdit(); !strings.Contains(edit.text, "发送格式") || !strings.Contains(edit.markup, "set:exadd") {
		t.Fatalf("cancel should restore panel: %+v", edit)
	}
}

func TestSettingsTypeFilterApplies(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	illust := makeArt(1, "百合")
	illust.Type = "illust"
	manga := makeArt(2, "百合")
	manga.Type = "manga"
	env.src.searchWorks = []model.Artwork{illust, manga}
	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))
	recs := env.msg.records()
	if len(recs) != 1 {
		t.Fatalf("default type filter should keep only illust: recs=%+v", recs)
	}
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "候选: 2 → 过滤: 1 → 可用: 1") {
		t.Fatalf("feedback=%q", msg)
	}

	if err := env.svc.HandleCallbackQuery(ctx, adminCallback("set:type:all")); err != nil {
		t.Fatal(err)
	}
	if edit := env.msg.lastEdit(); !strings.Contains(edit.text, "插画和漫画") || !strings.Contains(edit.markup, "✅ 插画和漫画") {
		t.Fatalf("panel after type=all: %+v", edit)
	}
}

func TestBothModeSendsPhotoAlbumThenDocumentAlbum(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	if _, err := env.settings.Update(func(st *settings.Settings) error { st.Send = settings.SendBoth; return nil }); err != nil {
		t.Fatal(err)
	}
	art := multiPageArt(60, 2, "百合")
	env.src.searchWorks = []model.Artwork{art}
	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))
	recs := env.msg.records()
	if len(recs) != 2 || recs[0].kind != "album_photo" || recs[1].kind != "album_document" {
		t.Fatalf("both mode should send photo album then document album, got %+v", recs)
	}
	if len(recs[0].items) != 2 || len(recs[1].items) != 2 {
		t.Fatalf("both mode item counts: %d / %d", len(recs[0].items), len(recs[1].items))
	}
	if recs[0].caption == "" || recs[1].caption != "" {
		t.Fatalf("both mode captions: photo=%q doc=%q", recs[0].caption, recs[1].caption)
	}
	if len(env.msg.messages) != 1 || !strings.Contains(env.msg.messages[0], "发送: 普通图 2 页 + 原图 2 页") {
		t.Fatalf("both feedback=%v", env.msg.messages)
	}
	if len(env.msg.replies) != 1 || env.msg.replies[0] != 1001 {
		t.Fatalf("feedback should reply to first photo album message: replies=%v", env.msg.replies)
	}
	joined := strings.Join(env.dl.urls, ",")
	for _, want := range []string{"60_p1_orig.jpg", "60_p2_orig.jpg"} {
		if strings.Count(joined, want) != 1 {
			t.Fatalf("both mode should download original %q once: %v", want, env.dl.urls)
		}
	}
	if strings.Contains(joined, "_large.jpg") {
		t.Fatalf("both mode should not download PhotoURL large urls: %v", env.dl.urls)
	}
	if _, ok := env.hist.LastSent(60); !ok {
		t.Fatal("both mode should record artwork once")
	}
}

func TestFeedbackButtonsRerollAndSettingsOpen(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	env.src.searchWorks = []model.Artwork{makeArt(70, "百合")}
	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))
	if len(env.msg.records()) != 1 {
		t.Fatalf("initial pick failed")
	}
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "pick:again") || strings.Contains(msg, "set:open") {
		t.Fatalf("feedback rich message should have reroll and no settings button: %q", msg)
	}

	clearMsgs(env)
	_ = env.svc.HandleCallbackQuery(ctx, adminCallback("pick:again"))
	if len(env.msg.records()) != 1 {
		t.Fatalf("pick:again should reroll, records=%d", len(env.msg.records()))
	}
	if strings.Join(env.src.lastSearchTags, ",") != "百合" {
		t.Fatalf("pick:again tags=%v", env.src.lastSearchTags)
	}

	clearMsgs(env)
	_ = env.svc.HandleCallbackQuery(ctx, adminCallback("set:open"))
	if !strings.Contains(env.msg.lastMessage(), "发送格式") || !strings.Contains(env.msg.lastMarkup(), "set:send:both") {
		t.Fatalf("set:open panel text=%q markup=%q", env.msg.lastMessage(), env.msg.lastMarkup())
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg(btnReroll))
	if len(env.msg.records()) != 1 || strings.Join(env.src.lastSearchTags, ",") != "百合" {
		t.Fatalf("reroll button failed: recs=%v tags=%v msgs=%v", env.msg.records(), env.src.lastSearchTags, env.msg.messages)
	}
}

func TestPlainTextQueryWithSettingsNum(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	if _, err := env.settings.Update(func(st *settings.Settings) error { st.Num = 2; return nil }); err != nil {
		t.Fatal(err)
	}
	env.src.searchWorks = []model.Artwork{makeArt(80, "百合"), makeArt(81, "百合")}
	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))
	if len(env.msg.records()) != 2 {
		t.Fatalf("plain text with num=2 should send 2, got %d", len(env.msg.records()))
	}
}
func TestSettingsAllowAIAllowsAIArtwork(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	aiArt := makeArt(7, "百合")
	aiArt.AIType = 2
	env.src.searchWorks = []model.Artwork{aiArt}

	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 百合")); err != nil {
		t.Fatal(err)
	}
	if len(env.msg.records()) != 0 {
		t.Fatalf("AI artwork should be excluded by default, records=%+v", env.msg.records())
	}

	clearMsgs(env)
	if err := env.svc.HandleCallbackQuery(ctx, adminCallback("set:ai:allow")); err != nil {
		t.Fatal(err)
	}
	if env.settings.Get().ExcludeAI {
		t.Fatal("set:ai:allow should disable AI exclusion")
	}
	if edit := env.msg.lastEdit(); !strings.Contains(edit.text, "AI：<b>允许</b>") || !strings.Contains(edit.markup, "✅ 允许AI") {
		t.Fatalf("settings panel after allow AI: text=%q markup=%q", edit.text, edit.markup)
	}

	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{aiArt}
	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 百合")); err != nil {
		t.Fatal(err)
	}
	if len(env.msg.records()) != 1 {
		t.Fatalf("AI artwork should be allowed after toggle, records=%+v", env.msg.records())
	}
}
