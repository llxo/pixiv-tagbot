package bot

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"

	tele "gopkg.in/telebot.v4"

	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/settings"
)

const (
	btnSettings    = "⚙️ 设置"
	btnReroll      = "🔁 再来一张"
	pendingExclude = "exclude"
)

func removeKeyboardMarkup() *tele.ReplyMarkup {
	return &tele.ReplyMarkup{RemoveKeyboard: true}
}

func mark(active bool, label string) string {
	if active {
		return "✅ " + label
	}
	return label
}

func containsInt(vals []int, v int) bool {
	for _, x := range vals {
		if x == v {
			return true
		}
	}
	return false
}

func settingsPanelMarkup(st settings.Settings) *tele.ReplyMarkup {
	lang := l10n.FromSettings(st.Language)
	tr := func(id string) string { return l10n.T(lang, id, nil) }
	rows := [][]tele.InlineButton{
		{
			{Text: mark(st.Send == settings.SendPhoto, tr("settings.send.photo")), Data: "set:send:photo"},
			{Text: mark(st.Send == settings.SendDocument, tr("settings.send.document")), Data: "set:send:document"},
			{Text: mark(st.Send == settings.SendBoth, tr("settings.send.both")), Data: "set:send:both"},
		},
	}
	numVals := []int{1, 2, 3, 5}
	if !containsInt(numVals, st.Num) {
		numVals = append(numVals, st.Num)
	}
	row := make([]tele.InlineButton, 0, len(numVals))
	for _, n := range numVals {
		row = append(row, tele.InlineButton{Text: mark(st.Num == n, strconv.Itoa(n)), Data: fmt.Sprintf("set:num:%d", n)})
	}
	rows = append(rows, row)
	rows = append(rows,
		[]tele.InlineButton{
			{Text: mark(st.NSFW == "off", tr("settings.nsfw.off")), Data: "set:nsfw:off"},
			{Text: mark(st.NSFW == "r18", tr("settings.nsfw.r18")), Data: "set:nsfw:r18"},
			{Text: mark(st.NSFW == "all", tr("settings.nsfw.all")), Data: "set:nsfw:all"},
		},
	)
	rows = append(rows,
		[]tele.InlineButton{
			{Text: mark(st.ExcludeAI, tr("settings.ai.exclude")), Data: "set:ai:exclude"},
			{Text: mark(!st.ExcludeAI, tr("settings.ai.allow")), Data: "set:ai:allow"},
		},
	)
	onlyIllust := false
	for _, typ := range st.ExcludeTypes {
		if typ == "manga" {
			onlyIllust = true
			break
		}
	}
	rows = append(rows,
		[]tele.InlineButton{
			{Text: mark(onlyIllust, tr("settings.type.only_illust")), Data: "set:type:illust"},
			{Text: mark(!onlyIllust, tr("settings.type.illust_manga")), Data: "set:type:all"},
		},
	)
	minVals := []int{50, 100, 300, 500, 1000}
	if st.MinBookmarks > 0 && !containsInt(minVals, st.MinBookmarks) {
		minVals = append(minVals, st.MinBookmarks)
	}
	minVals = append(minVals, 0)
	for start := 0; start < len(minVals); start += 3 {
		end := start + 3
		if end > len(minVals) {
			end = len(minVals)
		}
		row = make([]tele.InlineButton, 0, end-start)
		for _, n := range minVals[start:end] {
			label := strconv.Itoa(n)
			if n == 0 {
				label = tr("settings.unlimited")
			}
			row = append(row, tele.InlineButton{Text: mark(st.MinBookmarks == n, label), Data: fmt.Sprintf("set:min:%d", n)})
		}
		rows = append(rows, row)
	}
	limitVals := []int{3, 5, 10}
	if st.Limit > 0 && !containsInt(limitVals, st.Limit) {
		limitVals = append(limitVals, st.Limit)
	}
	limitVals = append(limitVals, 0)
	row = make([]tele.InlineButton, 0, len(limitVals))
	for _, n := range limitVals {
		label := strconv.Itoa(n)
		if n == 0 {
			label = tr("settings.unlimited")
		}
		row = append(row, tele.InlineButton{Text: mark(st.Limit == n, label), Data: fmt.Sprintf("set:limit:%d", n)})
	}
	rows = append(rows, row)
	rows = append(rows,
		[]tele.InlineButton{
			{Text: mark(st.Weight == "bookmarks", tr("settings.weight.bookmarks")), Data: "set:weight:bookmarks"},
			{Text: mark(st.Weight == "views", tr("settings.weight.views")), Data: "set:weight:views"},
			{Text: mark(st.Weight == "uniform", tr("settings.weight.uniform")), Data: "set:weight:uniform"},
		},
	)
	if len(st.ExcludeTags) > 0 {
		row = make([]tele.InlineButton, 0, len(st.ExcludeTags))
		for i, tag := range st.ExcludeTags {
			row = append(row, tele.InlineButton{Text: "❌ " + tag, Data: "set:exdel:" + strconv.Itoa(i)})
		}
		rows = append(rows, row)
	}
	rows = append(rows,
		[]tele.InlineButton{
			{Text: tr("settings.add_exclude"), Data: "set:exadd"},
			{Text: tr("settings.close"), Data: "set:close"},
		},
	)
	return &tele.ReplyMarkup{InlineKeyboard: rows}
}

func settingsPanelHTML(st settings.Settings) string {
	lang := l10n.FromSettings(st.Language)
	tr := func(id string) string { return l10n.T(lang, id, nil) }
	sendLabel := map[string]string{
		settings.SendPhoto:    tr("settings.send.photo"),
		settings.SendDocument: tr("settings.send.document"),
		settings.SendBoth:     tr("settings.send.both"),
	}[st.Send]
	nsfwLabel := map[string]string{
		"off": tr("settings.nsfw_short.off"),
		"r18": tr("settings.nsfw_short.r18"),
		"all": tr("settings.nsfw_short.all"),
	}[st.NSFW]
	weightLabel := map[string]string{
		"bookmarks": tr("settings.weight_short.bookmarks"),
		"views":     tr("settings.weight_short.views"),
		"uniform":   tr("settings.weight_short.uniform"),
	}[st.Weight]
	aiLabel := tr("settings.ai.value_allow")
	if st.ExcludeAI {
		aiLabel = tr("settings.ai.value_exclude")
	}
	typeLabel := tr("settings.type.illust_manga")
	for _, typ := range st.ExcludeTypes {
		if typ == "manga" {
			typeLabel = tr("settings.type.only_illust")
			break
		}
	}
	minLabel := tr("settings.unlimited")
	if st.MinBookmarks > 0 {
		minLabel = strconv.Itoa(st.MinBookmarks)
	}
	limitLabel := tr("settings.unlimited")
	if st.Limit > 0 {
		limitLabel = strconv.Itoa(st.Limit)
	}
	exclude := tr("common.none")
	if len(st.ExcludeTags) > 0 {
		exclude = html.EscapeString(strings.Join(st.ExcludeTags, " / "))
	}
	return l10n.T(lang, "settings.panel_html", map[string]any{
		"Send": sendLabel, "Num": st.Num, "NSFW": nsfwLabel, "AI": aiLabel,
		"Type": typeLabel, "Min": minLabel, "Limit": limitLabel,
		"Weight": weightLabel, "Exclude": exclude,
	})
}

func (s *Service) sendSettingsPanel(ctx context.Context, chatID, replyTo int64) error {
	st := s.settings.Get()
	_, err := s.sendRichMessage(ctx, chatID, settingsPanelHTML(st), replyTo, settingsPanelMarkup(st))
	return err
}

func (s *Service) setPending(chatID int64, kind string) {
	s.pendingMu.Lock()
	s.pending[chatID] = kind
	s.pendingMu.Unlock()
}

func (s *Service) getPending(chatID int64) string {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	return s.pending[chatID]
}

func (s *Service) clearPending(chatID int64) {
	s.pendingMu.Lock()
	delete(s.pending, chatID)
	delete(s.renameTarget, chatID)
	delete(s.scheduleTarget, chatID)
	s.pendingMu.Unlock()
}

// HandleCallbackQuery handles inline button presses from the settings panel
// and feedback messages.
func (s *Service) HandleCallbackQuery(ctx context.Context, cb *tele.Callback) error {
	if cb == nil || cb.Sender == nil || cb.Sender.ID != s.adminID {
		return nil
	}
	if err := s.bot.Respond(cb); err != nil {
		s.log.Warn("failed to answer callback query", "err", err)
	}
	if cb.Message == nil || cb.Message.Chat == nil {
		return nil
	}
	chatID := cb.Message.Chat.ID
	msgID := int64(cb.Message.ID)
	switch cb.Data {
	case "pick:again":
		msg := &tele.Message{ID: cb.Message.ID, Sender: cb.Sender, Chat: cb.Message.Chat, Text: "/pick"}
		return s.handleReroll(ctx, msg)
	case "set:open":
		return s.sendSettingsPanel(ctx, chatID, msgID)
	case "set:exadd":
		s.setPending(chatID, pendingExclude)
		markup := &tele.ReplyMarkup{InlineKeyboard: [][]tele.InlineButton{{
			{Text: s.t("common.cancel"), Data: "set:cancel"},
		}}}
		return s.editRichMessage(ctx, chatID, msgID, "<p>"+s.t("settings.exclude_prompt")+"</p>", markup)
	case "set:cancel":
		s.clearPending(chatID)
		st := s.settings.Get()
		return s.editRichMessage(ctx, chatID, msgID, settingsPanelHTML(st), settingsPanelMarkup(st))
	case "set:close":
		s.clearPending(chatID)
		return s.editRichMessage(ctx, chatID, msgID, "<p>"+s.t("settings.closed")+"</p>", nil)
	}
	if strings.HasPrefix(cb.Data, langCallbackPrefix) {
		return s.handleLangCallback(ctx, chatID, msgID, cb.Data)
	}
	if strings.HasPrefix(cb.Data, "tagdict:") {
		return s.handleTagDictCallback(ctx, chatID, msgID, cb.Data)
	}
	if strings.HasPrefix(cb.Data, "preset:") {
		return s.handlePresetCallback(ctx, chatID, msgID, cb.Data)
	}
	if strings.HasPrefix(cb.Data, "pub:") {
		return s.handlePublishCallback(ctx, chatID, msgID, cb.Data)
	}
	if strings.HasPrefix(cb.Data, "set:") {
		return s.handleSettingsCallback(ctx, chatID, msgID, cb.Data)
	}
	return nil
}

func (s *Service) handleSettingsCallback(ctx context.Context, chatID, msgID int64, data string) error {
	parts := strings.Split(data, ":")
	if len(parts) < 3 {
		return nil
	}
	key, val := parts[1], parts[2]
	s.clearPending(chatID)
	if _, err := s.settings.Update(func(st *settings.Settings) error {
		switch key {
		case "send":
			switch val {
			case settings.SendPhoto, settings.SendDocument, settings.SendBoth:
				st.Send = val
			default:
				return fmt.Errorf("invalid send format %q", val)
			}
		case "num":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 {
				return fmt.Errorf("invalid count %q", val)
			}
			st.Num = n
		case "nsfw":
			st.NSFW = val
		case "ai":
			switch val {
			case "exclude":
				st.ExcludeAI = true
			case "allow":
				st.ExcludeAI = false
			default:
				return fmt.Errorf("invalid AI setting %q", val)
			}
		case "type":
			switch val {
			case "all":
				st.ExcludeTypes = []string{}
			case "illust":
				st.ExcludeTypes = []string{"manga"}
			default:
				return fmt.Errorf("invalid type setting %q", val)
			}
		case "min":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return fmt.Errorf("invalid min bookmarks %q", val)
			}
			st.MinBookmarks = n
		case "limit":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return fmt.Errorf("invalid max pages %q", val)
			}
			st.Limit = n
		case "weight":
			st.Weight = val
		case "exdel":
			idx, err := strconv.Atoi(val)
			if err != nil || idx < 0 || idx >= len(st.ExcludeTags) {
				return fmt.Errorf("invalid exclusion %q", val)
			}
			st.ExcludeTags = append(st.ExcludeTags[:idx], st.ExcludeTags[idx+1:]...)
		default:
			return fmt.Errorf("unknown setting %q", key)
		}
		return nil
	}); err != nil {
		s.log.Error("failed to update settings", "data", data, "err", err)
	}
	st := s.settings.Get()
	return s.editRichMessage(ctx, chatID, msgID, settingsPanelHTML(st), settingsPanelMarkup(st))
}
