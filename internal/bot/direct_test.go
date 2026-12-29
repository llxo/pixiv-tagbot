package bot

import (
	"context"
	"os"
	"strings"
	"testing"

	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/settings"
)

const directCfg = `{"defaults":{"dedupe_days":0},"presets":{}}`

func clearMsgs(env *testEnv) {
	env.msg.mu.Lock()
	env.msg.messages = nil
	env.msg.messageMarkups = nil
	env.msg.sent = nil
	env.msg.photoCall = 0
	env.msg.docCall = 0
	env.msg.albumCall = 0
	env.msg.replies = nil
	env.msg.edits = nil
	env.msg.mu.Unlock()
}

func TestPickDirectTagMode(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()

	a1 := makeArt(1, "百合")
	a2 := makeArt(2, "百合", "校园")
	a3 := makeArt(3, "校园")
	env.src.searchWorks = []model.Artwork{a1, a2, a3}

	// /pick 百合 works with no presets configured
	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 百合")); err != nil {
		t.Fatal(err)
	}
	recs := env.msg.records()
	if len(recs) != 1 || (!strings.Contains(recs[0].caption, "T1") && !strings.Contains(recs[0].caption, "T2")) {
		t.Fatalf("direct /pick 百合 records=%+v", recs)
	}
	if strings.Join(env.src.lastSearchTags, ",") != "百合" || env.src.lastSearchArgs.match != "and" {
		t.Fatalf("direct search args: tags=%v match=%q", env.src.lastSearchTags, env.src.lastSearchArgs.match)
	}
	// feedback message is sent as a reply under the sent artwork message id
	if len(env.msg.messages) != 1 || len(env.msg.replies) != 1 || env.msg.replies[0] != 1001 {
		t.Fatalf("feedback not replied under artwork message: msgs=%v replies=%v", env.msg.messages, env.msg.replies)
	}
	for _, want := range []string{">T", "查询: 百合", "排除: 无", "候选: 3", "过滤: 1", "可用: 2", "发送: 1 页"} {
		if !strings.Contains(env.msg.messages[0], want) {
			t.Fatalf("feedback missing %q: %q", want, env.msg.messages[0])
		}
	}
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "pick:again") || strings.Contains(msg, "set:open") {
		t.Fatalf("feedback rich message should have reroll and no settings button: %q", msg)
	}

	// multi-tag AND
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{a1, a2, a3}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合 校园"))
	recs = env.msg.records()
	if len(recs) != 1 || !strings.Contains(recs[0].caption, "T2") {
		t.Fatalf("AND direct records=%+v", recs)
	}

	// OR via |
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{a1, a2, a3}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合|校园"))
	recs = env.msg.records()
	if len(recs) != 1 || env.src.lastSearchArgs.match != "or" ||
		strings.Join(env.src.lastSearchTags, ",") != "百合,校园" {
		t.Fatalf("OR direct records=%+v tags=%v match=%q", recs, env.src.lastSearchTags, env.src.lastSearchArgs.match)
	}

	// +tag by itself works as include
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{makeArt(5, "yuri")}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick +yuri"))
	recs = env.msg.records()
	if len(recs) != 1 || !strings.Contains(recs[0].caption, "T5") || strings.Join(env.src.lastSearchTags, ",") != "yuri" {
		t.Fatalf("+tag direct records=%+v tags=%v", recs, env.src.lastSearchTags)
	}

	// persistent settings state controls count
	if _, err := env.settings.Update(func(st *settings.Settings) error { st.Num = 2; return nil }); err != nil {
		t.Fatal(err)
	}
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{a1, a2}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合"))
	if len(env.msg.records()) != 2 {
		t.Fatalf("settings num=2 should send 2 works, got %d", len(env.msg.records()))
	}
	if _, err := env.settings.Update(func(st *settings.Settings) error { st.Num = 1; return nil }); err != nil {
		t.Fatal(err)
	}

	// persistent settings NSFW allows x_restrict=1
	nsfw := makeArt(6, "百合")
	nsfw.XRestrict = 1
	if _, err := env.settings.Update(func(st *settings.Settings) error { st.NSFW = "r18"; return nil }); err != nil {
		t.Fatal(err)
	}
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{nsfw}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合"))
	recs = env.msg.records()
	if len(recs) != 1 || !strings.Contains(recs[0].caption, "T6") {
		t.Fatalf("settings nsfw=r18 records=%+v msg=%q", recs, env.msg.lastMessage())
	}
	_, _ = env.settings.Update(func(st *settings.Settings) error { st.NSFW = "off"; return nil })

	// persistent settings document sends a document (single page) carrying the caption
	if _, err := env.settings.Update(func(st *settings.Settings) error { st.Send = settings.SendDocument; return nil }); err != nil {
		t.Fatal(err)
	}
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{a1}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合"))
	recs = env.msg.records()
	if len(recs) != 1 || recs[0].kind != "document" || recs[0].fileName != "1_p1.jpg" ||
		!strings.Contains(recs[0].caption, "<a href=\"https://www.pixiv.net/artworks/1\">T1</a>") {
		t.Fatalf("settings document records=%+v", recs)
	}
	if env.msg.photoCall != 0 || env.msg.albumCall != 0 {
		t.Fatalf("document mode must not send photos/albums: %+v", recs)
	}
	_, _ = env.settings.Update(func(st *settings.Settings) error { st.Send = settings.SendPhoto; return nil })

	// state-like command args give settings guidance; exclude-only query gives tag guidance
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick min=1000"))
	if !strings.Contains(env.msg.lastMessage(), "设置") {
		t.Fatalf("state arg guidance=%q", env.msg.lastMessage())
	}
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick -漫画"))
	if !strings.Contains(env.msg.lastMessage(), "请至少给出一个标签或 author=") {
		t.Fatalf("missing query guidance=%q", env.msg.lastMessage())
	}

	// direct author= query without tags
	clearMsgs(env)
	env.src.userWorks = map[int][]model.Artwork{123: {makeArt(9, "x")}}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick author=123"))
	recs = env.msg.records()
	if len(recs) != 1 || !strings.Contains(recs[0].caption, "T9") || len(env.src.userCalls) == 0 || env.src.userCalls[len(env.src.userCalls)-1] != 123 {
		t.Fatalf("direct author records=%+v userCalls=%v", recs, env.src.userCalls)
	}
}

func TestPickRerollAndReplyRefinement(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	a1 := makeArt(1, "百合")
	a2 := makeArt(2, "百合", "漫画")
	env.src.searchWorks = []model.Artwork{a1, a2}

	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合"))
	if len(env.msg.records()) != 1 {
		t.Fatalf("initial pick should send 1, got %d", len(env.msg.records()))
	}

	// /pick with no args replays the last query
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick"))
	if len(env.msg.records()) != 2 {
		t.Fatalf("/pick reroll should send again, got %d", len(env.msg.records()))
	}
	if strings.Join(env.src.lastSearchTags, ",") != "百合" {
		t.Fatalf("reroll tags=%v", env.src.lastSearchTags)
	}

	// replying -漫画 refines last query and rerolls (success is silent)
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{a1, a2}
	_ = env.svc.HandleMessage(ctx, adminMsg("-漫画"))
	recs := env.msg.records()
	if len(recs) != 1 || !strings.Contains(recs[0].caption, "T1") {
		t.Fatalf("refinement -漫画 records=%+v msgs=%v", recs, env.msg.messages)
	}
	if len(env.msg.messages) != 1 || !strings.Contains(env.msg.messages[0], ">T1<") ||
		!strings.Contains(env.msg.messages[0], "排除: 漫画") {
		t.Fatalf("refinement should send feedback with updated exclude: %v", env.msg.messages)
	}
	if len(env.msg.replies) != 1 || env.msg.replies[0] == 0 {
		t.Fatalf("refinement feedback should reply to artwork message: %v", env.msg.replies)
	}

	// adding an unsatisfied +校园 keeps the previous exclude and fails with reason
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("+校园"))
	if !strings.Contains(env.msg.lastMessage(), "未发送图片") {
		t.Fatalf("unsatisfied refinement reply=%q", env.msg.lastMessage())
	}

	// plain text without a slash is a direct tag query
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{a1, a2}
	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))
	if len(env.msg.records()) != 1 || strings.Join(env.src.lastSearchTags, ",") != "百合" {
		t.Fatalf("plain text tag query failed: recs=%v tags=%v msgs=%v", env.msg.records(), env.src.lastSearchTags, env.msg.messages)
	}

	// no last query: /pick explains; exclude-only text gives query guidance; +tag works directly
	fresh := newTestEnv(t, directCfg)
	_ = fresh.svc.HandleMessage(ctx, adminMsg("/pick"))
	if !strings.Contains(fresh.msg.lastMessage(), "还没有上次查询") {
		t.Fatalf("/pick without last query reply=%q", fresh.msg.lastMessage())
	}
	clearMsgs(fresh)
	_ = fresh.svc.HandleMessage(ctx, adminMsg("-漫画"))
	if !strings.Contains(fresh.msg.lastMessage(), "请至少给出一个标签或 author=") {
		t.Fatalf("exclude-only text reply=%q", fresh.msg.lastMessage())
	}
	clearMsgs(fresh)
	fresh.src.searchWorks = []model.Artwork{makeArt(7, "yuri")}
	_ = fresh.svc.HandleMessage(ctx, adminMsg("+yuri"))
	if len(fresh.msg.records()) != 1 || strings.Join(fresh.src.lastSearchTags, ",") != "yuri" {
		t.Fatalf("+tag plain query failed: recs=%v tags=%v msgs=%v", fresh.msg.records(), fresh.src.lastSearchTags, fresh.msg.messages)
	}
}

func TestSavePresetAndUseAtPreset(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	a1 := makeArt(1, "百合")
	env.src.searchWorks = []model.Artwork{a1}

	// Empty presets list gives guidance instead of a bare list
	_ = env.svc.HandleMessage(ctx, adminMsg("/presets"))
	if !strings.Contains(env.msg.lastMessage(), "还没有预设") {
		t.Fatalf("empty presets reply=%q", env.msg.lastMessage())
	}

	// Build a query with persistent document state, then save it
	_, _ = env.settings.Update(func(st *settings.Settings) error { st.Send = settings.SendDocument; return nil })
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合 -漫画"))
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/save 我的百合"))
	if !strings.Contains(env.msg.lastMessage(), "已保存 @我的百合") {
		t.Fatalf("save reply=%q", env.msg.lastMessage())
	}
	raw, err := os.ReadFile(env.presets)
	if err != nil || !strings.Contains(string(raw), `"我的百合"`) {
		t.Fatalf("preset file missing saved preset: err=%v content=%s", err, raw)
	}

	// /presets now lists it
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/presets"))
	if !strings.Contains(env.msg.lastMessage(), "我的百合") {
		t.Fatalf("presets after save=%q", env.msg.lastMessage())
	}

	// /pick @预设 replays saved query (photo + document because doc was saved)
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{a1}
	env.src.lastSearchTags = nil
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick @我的百合"))
	recs := env.msg.records()
	if len(recs) != 1 || recs[0].kind != "document" || recs[0].fileName != "1_p1.jpg" ||
		!strings.Contains(recs[0].caption, "<a href=\"https://www.pixiv.net/artworks/1\">T1</a>") {
		t.Fatalf("@preset records=%+v msg=%q", recs, env.msg.lastMessage())
	}
	if strings.Join(env.src.lastSearchTags, ",") != "百合" {
		t.Fatalf("@preset search tags=%v", env.src.lastSearchTags)
	}

	// Saving again reports update
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/save @我的百合"))
	if !strings.Contains(env.msg.lastMessage(), "已更新 @我的百合") {
		t.Fatalf("update save reply=%q", env.msg.lastMessage())
	}

	// /save without a name uses the first tag of the last query
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/save"))
	if !strings.Contains(env.msg.lastMessage(), "已保存 @百合") {
		t.Fatalf("save without name reply=%q", env.msg.lastMessage())
	}
	raw, err = os.ReadFile(env.presets)
	if err != nil || !strings.Contains(string(raw), `"百合"`) {
		t.Fatalf("preset file missing default-name preset: err=%v content=%s", err, raw)
	}
	// Too many args still show usage.
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/save a b"))
	if !strings.Contains(env.msg.lastMessage(), "用法: /save") {
		t.Fatalf("save usage reply=%q", env.msg.lastMessage())
	}
	fresh := newTestEnv(t, directCfg)
	_ = fresh.svc.HandleMessage(ctx, adminMsg("/save"))
	if !strings.Contains(fresh.msg.lastMessage(), "还没有上次查询") {
		t.Fatalf("save without query reply=%q", fresh.msg.lastMessage())
	}
}
