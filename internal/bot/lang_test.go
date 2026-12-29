package bot

import (
	"context"
	"strings"
	"testing"

	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/model"
)

func TestLangCommandAndCallback(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()

	_ = env.svc.HandleMessage(ctx, adminMsg("/lang"))
	if !strings.Contains(env.msg.lastMessage(), "语言") || !strings.Contains(env.msg.lastMarkup(), "lang:set:en") ||
		!strings.Contains(env.msg.lastMarkup(), "✅ 中文") {
		t.Fatalf("zh lang panel msg=%q markup=%q", env.msg.lastMessage(), env.msg.lastMarkup())
	}

	clearMsgs(env)
	if err := env.svc.HandleCallbackQuery(ctx, adminCallback("lang:set:en")); err != nil {
		t.Fatal(err)
	}
	if got := env.settings.Get().Language; got != "en" {
		t.Fatalf("language=%q want en", got)
	}
	if edit := env.msg.lastEdit(); !strings.Contains(edit.text, "Language") || !strings.Contains(edit.text, "✅ English") || edit.markup != "" {
		t.Fatalf("en panel edit=%+v", edit)
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/help"))
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "Send tags directly") || strings.Contains(msg, "直接发标签") {
		t.Fatalf("en help=%q", msg)
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/settings"))
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "Settings") || !strings.Contains(msg, "Illustration only") || strings.Contains(msg, "发送格式") {
		t.Fatalf("en settings=%q", msg)
	}
	if mk := env.msg.lastMarkup(); !strings.Contains(mk, "✅ Illustration only") || !strings.Contains(mk, "Close") {
		t.Fatalf("en settings markup=%q", mk)
	}

	art := makeArt(101, "百合")
	art.Type = "illust"
	art.Pages = append(art.Pages, model.Page{PhotoURL: "p2", OriginalURL: "p2_orig"})
	env.src.searchWorks = []model.Artwork{art}
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "Author:") || !strings.Contains(msg, "2 pages") ||
		!strings.Contains(msg, "Candidates: 1") || !strings.Contains(msg, "Sent: 2 pages") || strings.Contains(msg, "作者:") {
		t.Fatalf("en feedback=%q", msg)
	}
	if len(env.msg.sent) == 0 || !strings.Contains(env.msg.sent[0].caption, "Artist:") {
		t.Fatalf("en caption not localized: %+v", env.msg.sent)
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/lang ja"))
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "言語を切り替えました") {
		t.Fatalf("ja switch=%q", msg)
	}
	if got := env.settings.Get().Language; got != "ja" {
		t.Fatalf("language=%q want ja", got)
	}
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/settings"))
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "設定") || strings.Contains(msg, "发送格式") {
		t.Fatalf("ja settings=%q", msg)
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/lang zh"))
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "已切换语言：中文") {
		t.Fatalf("zh switch=%q", msg)
	}
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/lang xx"))
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "不支持的语言") {
		t.Fatalf("unsupported=%q", msg)
	}
}

func TestBotCommandsLocalized(t *testing.T) {
	if got := BotCommands(l10n.En); len(got) == 0 || got[0].Command != "pick" || got[0].Description != "Pick and send artworks by tag or preset" {
		t.Fatalf("en commands=%+v", got)
	}
	if got := BotCommands(l10n.Ja); len(got) == 0 || !strings.Contains(got[0].Description, "抽選") {
		t.Fatalf("ja commands=%+v", got)
	}
}
