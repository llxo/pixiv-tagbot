package bot

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"pixiv-tagbot/internal/config"
)

func TestScheduleCommandSetListClear(t *testing.T) {
	env := newTestEnv(t, baseCfg)
	if err := env.svc.StartScheduler(); err != nil {
		t.Fatal(err)
	}
	defer env.svc.StopScheduler()
	ctx := context.Background()

	_ = env.svc.HandleMessage(ctx, adminMsg("/schedule"))
	if env.msg.lastMessage() != "没有定时任务" {
		t.Fatalf("empty schedule list=%q", env.msg.lastMessage())
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/schedule 不存在 1h"))
	if !strings.Contains(env.msg.lastMessage(), "没有预设 @不存在") {
		t.Fatalf("missing preset reply=%q", env.msg.lastMessage())
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/schedule 风景"))
	if !strings.Contains(env.msg.lastMessage(), "用法: /schedule") {
		t.Fatalf("usage reply=%q", env.msg.lastMessage())
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/schedule 风景 bad cron"))
	if !strings.Contains(env.msg.lastMessage(), "schedule 无效") {
		t.Fatalf("invalid cron reply=%q", env.msg.lastMessage())
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/schedule 风景 1h"))
	out := env.msg.lastMessage()
	if !strings.Contains(out, "已设置 @风景 定时") || !strings.Contains(out, "<code>1h</code>") || !strings.Contains(out, "下次:") {
		t.Fatalf("set schedule reply=%q", out)
	}
	loaded, err := config.LoadPresets(env.presets)
	if err != nil {
		t.Fatalf("LoadPresets: %v", err)
	}
	p, _ := loaded.ResolvePreset("风景")
	if p.Schedule != "1h" || p.ScheduleStart.IsZero() {
		t.Fatalf("schedule not persisted: %+v", p)
	}
	raw, _ := os.ReadFile(env.presets)
	if !strings.Contains(string(raw), `"schedule": "1h"`) {
		t.Fatalf("preset file missing schedule:\n%s", raw)
	}
	if env.svc.NextScheduledCount() != 1 {
		t.Fatalf("scheduled entries=%d, want 1", env.svc.NextScheduledCount())
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/schedule"))
	out = env.msg.lastMessage()
	if !strings.Contains(out, "风景") || !strings.Contains(out, "1h") || !strings.Contains(out, "下次") {
		t.Fatalf("schedule list reply=%q", out)
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/schedule @风景 off"))
	if !strings.Contains(env.msg.lastMessage(), "已取消 @风景 的定时") {
		t.Fatalf("clear schedule reply=%q", env.msg.lastMessage())
	}
	loaded, err = config.LoadPresets(env.presets)
	if err != nil {
		t.Fatalf("LoadPresets after clear: %v", err)
	}
	p, _ = loaded.ResolvePreset("风景")
	if p.Schedule != "" || !p.ScheduleStart.IsZero() {
		t.Fatalf("schedule should be cleared: %+v", p)
	}
	if env.svc.NextScheduledCount() != 0 {
		t.Fatalf("scheduled entries=%d, want 0", env.svc.NextScheduledCount())
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/schedule"))
	if env.msg.lastMessage() != "没有定时任务" {
		t.Fatalf("schedule list after clear=%q", env.msg.lastMessage())
	}
}

func TestLegacyScheduleAnchorsStaggeredByMinute(t *testing.T) {
	cfg := `{"defaults":{"min_bookmarks":0},"presets":{
		"a":{"tags":["a"],"schedule":"1h"},
		"b":{"tags":["b"],"schedule":"1h"},
		"c":{"tags":["c"],"schedule":"1h"}
	}}`
	env := newTestEnv(t, cfg)
	now := time.Now()
	env.svc.now = func() time.Time { return now }
	if err := env.svc.StartScheduler(); err != nil {
		t.Fatal(err)
	}
	defer env.svc.StopScheduler()
	starts := env.svc.scheduledStarts()
	if starts["a"].Sub(starts["b"]) != time.Minute || starts["b"].Sub(starts["c"]) != time.Minute {
		t.Fatalf("legacy anchors should be 1 minute apart: %+v", starts)
	}
}

func TestNextScheduledRunAnchoredToStart(t *testing.T) {
	start := time.Date(2026, 1, 2, 10, 5, 0, 0, time.UTC)
	cases := []struct {
		now  time.Time
		want time.Time
	}{
		{start, time.Date(2026, 1, 2, 11, 5, 0, 0, time.UTC)},
		{time.Date(2026, 1, 2, 11, 6, 0, 0, time.UTC), time.Date(2026, 1, 2, 12, 5, 0, 0, time.UTC)},
		{time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC), start},
	}
	for _, tc := range cases {
		if got := nextScheduledRun(start, tc.now, time.Hour); !got.Equal(tc.want) {
			t.Fatalf("nextScheduledRun(start, %v) = %v, want %v", tc.now, got, tc.want)
		}
	}
}
