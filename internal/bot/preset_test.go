package bot

import (
	"context"
	"os"
	"strings"
	"testing"

	"pixiv-tagbot/internal/config"
)

func TestPresetsPanelRenameAndDeleteButtons(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	if err := env.svc.StartScheduler(); err != nil {
		t.Fatal(err)
	}
	defer env.svc.StopScheduler()
	ctx := context.Background()

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/presets"))
	msg := env.msg.lastMessage()
	for _, want := range []string{"<h4>预设</h4>", "风景", "风景预设", "标签: 風景", "<p><b>@风景</b>", "<tg-button", `data="preset:ren:0"`, `data="preset:del:0"`} {
		if !strings.Contains(msg, want) {
			t.Fatalf("presets panel missing %q: %q", want, msg)
		}
	}
	if strings.Contains(msg, "(and)") {
		t.Fatalf("presets panel should hide match mode: %q", msg)
	}
	start := strings.Index(msg, "<p><b>@风景</b>")
	if start < 0 {
		t.Fatalf("presets panel missing preset paragraph: %q", msg)
	}
	end := strings.Index(msg[start:], "</p>")
	if end < 0 {
		t.Fatalf("presets panel missing closing paragraph: %q", msg)
	}
	line := msg[start : start+end]
	for _, want := range []string{"风景预设", "标签: 風景", "改名", "删除"} {
		if !strings.Contains(line, want) {
			t.Fatalf("preset line missing %q: %q", want, line)
		}
	}
	if strings.Contains(msg, "<tg-button-row") {
		t.Fatalf("presets panel should use inline buttons: %q", msg)
	}
	for _, emoji := range []string{"📌", "✨", "🎁", "✏️", "🗑", "🔄"} {
		if strings.Contains(msg, emoji) {
			t.Fatalf("presets panel should not contain emoji %q: %q", emoji, msg)
		}
	}

	// /del command is gone: unknown command must not delete the preset.
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/del 风景"))
	if loaded, err := config.LoadPresets(env.presets); err != nil {
		t.Fatalf("LoadPresets: %v", err)
	} else if _, ok := loaded.ResolvePreset("风景"); !ok {
		t.Fatal("/del should no longer delete presets")
	}

	// Give the preset a schedule; renaming must keep it and rebuild cron.
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/schedule 风景 1h"))
	if env.svc.NextScheduledCount() != 1 {
		t.Fatalf("scheduled entries=%d, want 1", env.svc.NextScheduledCount())
	}

	// Click rename -> waiting for new name.
	clearMsgs(env)
	_ = env.svc.HandleCallbackQuery(ctx, adminCallback("preset:ren:0"))
	if edit := env.msg.lastEdit(); !strings.Contains(edit.text, "新名称") || !strings.Contains(edit.text, "@<b>风景</b>") ||
		!strings.Contains(edit.text, "<tg-button") || !strings.Contains(edit.text, `data="preset:cancel"`) ||
		strings.Contains(edit.text, "<tg-button-row") || edit.markup != "" {
		t.Fatalf("rename prompt=%+v", edit)
	}

	// Invalid new name reports error and keeps waiting.
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("bad name"))
	if !strings.Contains(env.msg.lastMessage(), "重命名失败") {
		t.Fatalf("invalid rename reply=%q", env.msg.lastMessage())
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("新风景"))
	msg = env.msg.lastMessage()
	if !strings.Contains(msg, "已重命名 @风景 → @新风景") || !strings.Contains(msg, "新风景") ||
		!strings.Contains(msg, "<tg-button") || !strings.Contains(msg, `data="preset:del:0"`) ||
		strings.Contains(msg, "<tg-button-row") {
		t.Fatalf("rename reply=%q", msg)
	}
	loaded, err := config.LoadPresets(env.presets)
	if err != nil {
		t.Fatalf("LoadPresets: %v", err)
	}
	p, ok := loaded.ResolvePreset("新风景")
	if !ok || p.Schedule != "1h" || p.Description != "风景预设" {
		t.Fatalf("renamed preset mismatch: %+v ok=%v", p, ok)
	}
	if _, ok := loaded.ResolvePreset("风景"); ok {
		t.Fatal("old preset name still exists")
	}
	if env.svc.NextScheduledCount() != 1 {
		t.Fatalf("scheduled entries=%d, want 1 after rename", env.svc.NextScheduledCount())
	}

	// Click delete on refreshed panel.
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/presets"))
	if !strings.Contains(env.msg.lastMessage(), `data="preset:del:0"`) {
		t.Fatalf("refreshed panel=%q", env.msg.lastMessage())
	}
	clearMsgs(env)
	_ = env.svc.HandleCallbackQuery(ctx, adminCallback("preset:del:0"))
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "已删除 @新风景") || !strings.Contains(msg, "还没有预设") {
		t.Fatalf("delete panel message=%q", msg)
	}
	if edit := env.msg.lastEdit(); edit.text != "" {
		t.Fatalf("delete callback should not edit old panel: %+v", edit)
	}
	raw, _ := os.ReadFile(env.presets)
	if strings.Contains(string(raw), "新风景") {
		t.Fatalf("deleted preset still in file:\n%s", raw)
	}
	if env.svc.NextScheduledCount() != 0 {
		t.Fatalf("scheduled entries=%d, want 0 after delete", env.svc.NextScheduledCount())
	}
	loaded, err = config.LoadPresets(env.presets)
	if err != nil {
		t.Fatalf("LoadPresets after delete: %v", err)
	}
	if _, ok := loaded.ResolvePreset("新风景"); ok {
		t.Fatal("preset should be deleted")
	}

	// Empty panel shows guidance without preset buttons.
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/presets"))
	if !strings.Contains(env.msg.lastMessage(), "还没有预设") {
		t.Fatalf("empty panel=%q", env.msg.lastMessage())
	}
	if strings.Contains(env.msg.lastMessage(), "preset:") {
		t.Fatalf("empty panel should not have preset buttons: %q", env.msg.lastMessage())
	}
}

func TestPresetScheduleButtonInput(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	if err := env.svc.StartScheduler(); err != nil {
		t.Fatal(err)
	}
	defer env.svc.StopScheduler()
	ctx := context.Background()

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/presets"))
	msg := env.msg.lastMessage()
	ren := strings.Index(msg, ">改名<")
	sched := strings.Index(msg, `data="preset:sched:0">定时<`)
	del := strings.Index(msg, ">删除<")
	if ren < 0 || sched < 0 || del < 0 || !(ren < sched && sched < del) {
		t.Fatalf("定时 button should be between 改名 and 删除: %q", msg)
	}

	clearMsgs(env)
	_ = env.svc.HandleCallbackQuery(ctx, adminCallback("preset:sched:0"))
	if edit := env.msg.lastEdit(); !strings.Contains(edit.text, "定时间隔") || !strings.Contains(edit.text, "1h") ||
		!strings.Contains(edit.text, `data="preset:cancel"`) {
		t.Fatalf("schedule prompt=%+v", edit)
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("1x"))
	if !strings.Contains(env.msg.lastMessage(), "schedule 无效") {
		t.Fatalf("invalid schedule reply=%q", env.msg.lastMessage())
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("1h"))
	out := env.msg.lastMessage()
	if !strings.Contains(out, "已设置 @风景 定时: 1h") || !strings.Contains(out, "下次") {
		t.Fatalf("set schedule reply=%q", out)
	}
	loaded, err := config.LoadPresets(env.presets)
	if err != nil {
		t.Fatalf("LoadPresets: %v", err)
	}
	if p, _ := loaded.ResolvePreset("风景"); p.Schedule != "1h" {
		t.Fatalf("schedule not persisted: %+v", p)
	}
	if env.svc.NextScheduledCount() != 1 {
		t.Fatalf("scheduled entries=%d, want 1", env.svc.NextScheduledCount())
	}

	// Click 定时 again and reply off to clear.
	clearMsgs(env)
	_ = env.svc.HandleCallbackQuery(ctx, adminCallback("preset:sched:0"))
	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("off"))
	if !strings.Contains(env.msg.lastMessage(), "已取消 @风景 的定时") {
		t.Fatalf("clear schedule reply=%q", env.msg.lastMessage())
	}
	loaded, err = config.LoadPresets(env.presets)
	if err != nil {
		t.Fatalf("LoadPresets after off: %v", err)
	}
	if p, _ := loaded.ResolvePreset("风景"); p.Schedule != "" {
		t.Fatalf("schedule should be cleared: %+v", p)
	}
	if env.svc.NextScheduledCount() != 0 {
		t.Fatalf("scheduled entries=%d, want 0", env.svc.NextScheduledCount())
	}
}
