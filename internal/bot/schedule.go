package bot

import (
	"context"
	"strings"
	"time"

	"pixiv-tagbot/internal/config"
	"pixiv-tagbot/internal/telegram"
)

// handleSchedule implements /schedule:
//   - /schedule               list scheduled presets and next run time
//   - /schedule 名称 1h        set or update a preset's interval schedule
//   - /schedule 名称 off      clear a preset's schedule
func (s *Service) handleSchedule(ctx context.Context, msg *telegram.Message, args []string) error {
	if len(args) == 0 {
		return s.reply(ctx, msg, s.schedulesText())
	}
	name := strings.TrimSpace(strings.TrimPrefix(args[0], "@"))
	if name == "" {
		return s.reply(ctx, msg, s.t("schedule.usage"))
	}
	cfg := s.currentConfig()
	if _, ok := cfg.ResolvePreset(name); !ok {
		return s.reply(ctx, msg, s.tf("schedule.no_preset", map[string]any{"Name": escapeHTML(name)}))
	}
	if len(args) == 1 {
		return s.reply(ctx, msg, s.t("schedule.usage"))
	}

	if len(args) == 2 && strings.EqualFold(args[1], "off") {
		if err := config.UpdatePresetSchedule(s.presetsPath, name, "", time.Time{}); err != nil {
			return s.reply(ctx, msg, s.tf("schedule.cancel_failed", map[string]any{"Err": escapeHTML(err.Error())}))
		}
		if err := s.reloadPresetsFromDisk(); err != nil {
			return s.reply(ctx, msg, s.tf("schedule.cancel_reload_failed", map[string]any{"Err": escapeHTML(err.Error())}))
		}
		return s.reply(ctx, msg, s.tf("schedule.cancelled", map[string]any{"Name": escapeHTML(name)}))
	}

	expr := strings.Join(args[1:], "")
	interval, err := config.ParseSchedule(expr)
	if err != nil {
		return s.reply(ctx, msg, s.tf("schedule.invalid", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	now := s.now()
	if err := config.UpdatePresetSchedule(s.presetsPath, name, expr, now); err != nil {
		return s.reply(ctx, msg, s.tf("schedule.save_failed", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	if err := s.reloadPresetsFromDisk(); err != nil {
		return s.reply(ctx, msg, s.tf("schedule.saved_reload_failed", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	next := now.In(cfg.Location()).Add(interval)
	return s.reply(ctx, msg, s.tf("schedule.set", map[string]any{
		"Name": escapeHTML(name),
		"Expr": escapeHTML(expr),
		"Next": next.Format("2006-01-02 15:04"),
	}))
}

// reloadPresetsFromDisk reloads the presets JSON and rebuilds the scheduler.
func (s *Service) reloadPresetsFromDisk() error {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	newCfg, err := config.LoadPresets(s.presetsPath)
	if err != nil {
		return err
	}
	s.cfgMu.Lock()
	s.cfg = newCfg
	s.cfgMu.Unlock()
	s.pruneHistory(newCfg)
	return s.rebuildSchedulerIfStarted()
}

func (s *Service) schedulesText() string {
	cfg := s.currentConfig()
	now := s.now()
	starts := s.scheduledStarts()
	legacy := 0
	var sb strings.Builder
	for _, p := range cfg.PresetList() {
		if p.Schedule == "" {
			continue
		}
		if sb.Len() == 0 {
			sb.WriteString(s.t("schedule.list_title") + "\n")
		}
		nextText := ""
		if interval, err := config.ParseSchedule(p.Schedule); err == nil {
			start := p.ScheduleStart
			if st, ok := starts[p.Name]; ok {
				start = st
			} else if start.IsZero() {
				start = now.Add(-time.Duration(legacy) * time.Minute)
				legacy++
			}
			next := nextScheduledRun(start, now, interval).In(cfg.Location())
			nextText = s.tf("schedule.next_suffix", map[string]any{"Next": next.Format("2006-01-02 15:04")})
		}
		sb.WriteString(s.tf("schedule.entry", map[string]any{
			"Name":     escapeHTML(p.Name),
			"Schedule": escapeHTML(p.Schedule),
			"Next":     nextText,
		}))
		sb.WriteString("\n")
	}
	if sb.Len() == 0 {
		return s.t("schedule.empty")
	}
	return strings.TrimRight(sb.String(), "\n")
}
