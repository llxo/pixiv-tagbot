package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"pixiv-tagbot/internal/config"
)

const (
	pendingRename        = "rename"
	pendingSchedule      = "schedule"
	presetCancelCallback = "preset:cancel"
)

// sendPresetsPanel sends the rich /presets card with inline action buttons.
func (s *Service) sendPresetsPanel(ctx context.Context, chatID, replyTo int64, note string) error {
	cfg := s.currentConfig()
	_, err := s.msg.SendRichMessage(ctx, chatID, s.presetsPanelHTML(cfg, note), replyTo, "")
	return err
}

func (s *Service) presetQueryParts(p config.ResolvedPreset) []string {
	var parts []string
	if len(p.Tags) > 0 {
		sep := " "
		if p.Match == "or" {
			sep = " | "
		}
		parts = append(parts, s.tf("query.tags", map[string]any{"Value": strings.Join(p.Tags, sep)}))
	}
	if len(p.Authors) > 0 {
		ids := make([]string, len(p.Authors))
		for i, id := range p.Authors {
			ids[i] = fmt.Sprintf("%d", id)
		}
		parts = append(parts, s.tf("query.authors", map[string]any{"Value": strings.Join(ids, ",")}))
	}
	if len(p.ExcludeTags) > 0 {
		parts = append(parts, s.tf("query.exclude", map[string]any{"Value": strings.Join(p.ExcludeTags, " / ")}))
	}
	return parts
}

func (s *Service) presetsPanelHTML(cfg *config.Config, note string) string {
	list := cfg.PresetList()
	var b strings.Builder
	if note != "" {
		b.WriteString("<p>")
		b.WriteString(escapeHTML(note))
		b.WriteString("</p>\n")
	}
	b.WriteString("<h4>" + s.t("preset.title") + "</h4>\n")
	if len(list) == 0 {
		b.WriteString("<p>" + s.t("preset.empty") + "</p>")
		return b.String()
	}
	for i, p := range list {
		segments := make([]string, 0, 2)
		if p.Description != "" {
			segments = append(segments, escapeHTML(p.Description))
		}
		if parts := s.presetQueryParts(p); len(parts) > 0 {
			segments = append(segments, escapeHTML(strings.Join(parts, " · ")))
		}
		b.WriteString("<p><b>@")
		b.WriteString(escapeHTML(p.Name))
		b.WriteString("</b>")
		if len(segments) > 0 {
			b.WriteString(" ")
			b.WriteString(strings.Join(segments, " · "))
		}
		b.WriteString(" ")
		fmt.Fprintf(&b, "<tg-button type=\"callback_data\" data=\"preset:ren:%d\">%s</tg-button>", i, escapeHTML(s.t("preset.rename_btn")))
		b.WriteString(" ")
		fmt.Fprintf(&b, "<tg-button type=\"callback_data\" data=\"preset:sched:%d\">%s</tg-button>", i, escapeHTML(s.t("preset.schedule_btn")))
		b.WriteString(" ")
		fmt.Fprintf(&b, "<tg-button type=\"callback_data\" data=\"preset:del:%d\">%s</tg-button>", i, escapeHTML(s.t("preset.delete_btn")))
		b.WriteString("</p>\n")
	}
	return b.String()
}

// handlePresetCallback handles the inline buttons on the /presets card.
func (s *Service) handlePresetCallback(ctx context.Context, chatID, msgID int64, data string) error {
	if data == presetCancelCallback {
		s.clearPending(chatID)
		return s.msg.SendMessage(ctx, chatID, s.t("common.cancelled"), msgID)
	}
	parts := strings.Split(data, ":")
	if len(parts) != 3 {
		return nil
	}
	idx, err := strconv.Atoi(parts[2])
	if err != nil {
		return nil
	}
	list := s.currentConfig().PresetList()
	if idx < 0 || idx >= len(list) {
		return s.sendPresetsPanel(ctx, chatID, msgID, s.t("preset.list_changed"))
	}
	p := list[idx]
	switch parts[1] {
	case "ren":
		s.setRenamePending(chatID, p.Name)
		html := fmt.Sprintf("<p>%s <tg-button type=\"callback_data\" data=\"%s\">%s</tg-button></p>",
			s.tf("preset.rename_prompt", map[string]any{"Name": escapeHTML(p.Name)}), presetCancelCallback, escapeHTML(s.t("common.cancel")))
		return s.msg.EditRichMessageText(ctx, chatID, msgID, html, "")
	case "sched":
		s.setSchedulePending(chatID, p.Name)
		html := fmt.Sprintf("<p>%s <tg-button type=\"callback_data\" data=\"%s\">%s</tg-button></p>",
			s.tf("preset.schedule_prompt", map[string]any{"Name": escapeHTML(p.Name)}), presetCancelCallback, escapeHTML(s.t("common.cancel")))
		return s.msg.EditRichMessageText(ctx, chatID, msgID, html, "")
	case "del":
		s.clearPending(chatID)
		note := s.tf("preset.deleted", map[string]any{"Name": escapeHTML(p.Name)})
		if err := config.DeletePreset(s.presetsPath, p.Name); err != nil {
			note = s.tf("preset.delete_failed", map[string]any{"Err": escapeHTML(err.Error())})
		} else if err := s.reloadPresetsFromDisk(); err != nil {
			note = s.tf("preset.delete_reload_failed", map[string]any{"Err": escapeHTML(err.Error())})
		}
		return s.sendPresetsPanel(ctx, chatID, msgID, note)
	}
	return nil
}

func (s *Service) setRenamePending(chatID int64, oldName string) {
	s.pendingMu.Lock()
	s.pending[chatID] = pendingRename
	s.renameTarget[chatID] = oldName
	s.pendingMu.Unlock()
}

func (s *Service) getRenameTarget(chatID int64) (string, bool) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	name, ok := s.renameTarget[chatID]
	return name, ok
}

func (s *Service) setSchedulePending(chatID int64, name string) {
	s.pendingMu.Lock()
	s.pending[chatID] = pendingSchedule
	s.scheduleTarget[chatID] = name
	s.pendingMu.Unlock()
}

func (s *Service) getScheduleTarget(chatID int64) (string, bool) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	name, ok := s.scheduleTarget[chatID]
	return name, ok
}
