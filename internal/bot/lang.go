package bot

import (
	"context"
	"fmt"
	"strings"

	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/settings"
	"pixiv-tagbot/internal/telegram"
)

const langCallbackPrefix = "lang:set:"

// BotCommands returns the Telegram command menu in the given language.
func BotCommands(lang l10n.Lang) []telegram.BotCommand {
	return []telegram.BotCommand{
		{Command: "pick", Description: l10n.T(lang, "cmd.desc.pick", nil)},
		{Command: "settings", Description: l10n.T(lang, "cmd.desc.settings", nil)},
		{Command: "schedule", Description: l10n.T(lang, "cmd.desc.schedule", nil)},
		{Command: "save", Description: l10n.T(lang, "cmd.desc.save", nil)},
		{Command: "presets", Description: l10n.T(lang, "cmd.desc.presets", nil)},
		{Command: "refresh", Description: l10n.T(lang, "cmd.desc.refresh", nil)},
		{Command: "tagdict", Description: l10n.T(lang, "cmd.desc.tagdict", nil)},
		{Command: "lang", Description: l10n.T(lang, "cmd.desc.lang", nil)},
		{Command: "id", Description: l10n.T(lang, "cmd.desc.chat_id", nil)},
		{Command: "help", Description: l10n.T(lang, "cmd.desc.help", nil)},
	}
}

func langPanelHTML(lang l10n.Lang) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<h4>%s</h4>\n<p>%s</p>\n",
		l10n.T(lang, "lang.panel.title", nil),
		l10n.T(lang, "lang.panel.prompt", nil))
	b.WriteString("<tg-button-row align=\"center\">")
	for _, candidate := range l10n.Supported() {
		fmt.Fprintf(&b, "<tg-button type=\"callback_data\" data=\"%s\">%s</tg-button>",
			langCallbackPrefix+string(candidate), escapeHTML(mark(lang == candidate, l10n.NativeName(candidate))))
	}
	b.WriteString("</tg-button-row>")
	return b.String()
}

func (s *Service) sendLangPanel(ctx context.Context, chatID, replyTo int64) error {
	lang := s.lang()
	_, err := s.msg.SendRichMessage(ctx, chatID, langPanelHTML(lang), replyTo, "")
	return err
}

func (s *Service) sendLangRich(ctx context.Context, chatID, replyTo int64, html string) error {
	_, err := s.msg.SendRichMessage(ctx, chatID, "<p>"+html+"</p>", replyTo, "")
	return err
}

func (s *Service) handleLang(ctx context.Context, msg *telegram.Message, args []string) error {
	if len(args) == 0 {
		return s.sendLangPanel(ctx, msg.Chat.ID, msg.MessageID)
	}
	if len(args) != 1 {
		return s.sendLangRich(ctx, msg.Chat.ID, msg.MessageID, s.t("lang.usage"))
	}
	lang, ok := l10n.Parse(args[0])
	if !ok {
		return s.sendLangRich(ctx, msg.Chat.ID, msg.MessageID, s.tf("lang.unsupported", map[string]any{"Lang": escapeHTML(strings.TrimSpace(args[0]))}))
	}
	if err := s.setLanguage(ctx, lang); err != nil {
		s.log.Error("failed to switch language", "err", err)
		return s.sendLangRich(ctx, msg.Chat.ID, msg.MessageID, s.tf("service.settings_save_failed", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	return s.sendLangRich(ctx, msg.Chat.ID, msg.MessageID, s.tf("lang.switched", map[string]any{"Name": l10n.NativeName(lang)}))
}

func (s *Service) handleLangCallback(ctx context.Context, chatID, msgID int64, data string) error {
	lang, ok := l10n.Parse(strings.TrimPrefix(data, langCallbackPrefix))
	if !ok {
		return nil
	}
	if err := s.setLanguage(ctx, lang); err != nil {
		s.log.Error("failed to switch language", "err", err)
		return s.sendLangRich(ctx, chatID, msgID, s.tf("service.settings_save_failed", map[string]any{"Err": escapeHTML(err.Error())}))
	}
	return s.msg.EditRichMessageText(ctx, chatID, msgID, langPanelHTML(lang), "")
}

func (s *Service) setLanguage(ctx context.Context, lang l10n.Lang) error {
	if _, err := s.settings.Update(func(st *settings.Settings) error {
		st.Language = string(lang)
		return nil
	}); err != nil {
		return err
	}
	if _, _, err := s.ApplyTagDictLanguage(); err != nil {
		s.log.Warn("failed to apply tag dictionary for language", "err", err)
	}
	if err := s.msg.SetMyCommands(ctx, BotCommands(lang)); err != nil {
		s.log.Warn("failed to update bot commands", "err", err)
	}
	return nil
}
