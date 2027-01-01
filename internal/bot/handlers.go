package bot

import (
	"context"
	"fmt"

	tele "gopkg.in/telebot.v4"
)

func (s *Service) isAdminMessage(msg *tele.Message) bool {
	return msg != nil && msg.Chat != nil && msg.Sender != nil && msg.Sender.ID == s.adminID
}

// RegisterHandlers wires Telegram updates to the service using telebot routing.
func (s *Service) RegisterHandlers(b *tele.Bot, ctx context.Context) {
	dispatchMessage := func(c tele.Context) error {
		msg := c.Message()
		if msg == nil {
			return nil
		}
		if msg.AutomaticForward {
			if err := s.HandleDiscussionForward(ctx, msg); err != nil {
				s.log.Error("failed to handle discussion forward", "err", err)
			}
			return nil
		}
		if err := s.HandleMessage(ctx, msg); err != nil {
			s.log.Error("failed to handle message", "err", err)
		}
		return nil
	}
	b.Handle(tele.OnText, dispatchMessage)
	b.Handle(tele.OnMedia, dispatchMessage)
	b.Handle(tele.OnCallback, func(c tele.Context) error {
		if err := s.HandleCallbackQuery(ctx, c.Callback()); err != nil {
			s.log.Error("failed to handle callback query", "err", err)
		}
		return nil
	})

	command := func(fn func(ctx context.Context, msg *tele.Message, args []string) error) tele.HandlerFunc {
		return func(c tele.Context) error {
			msg := c.Message()
			if !s.isAdminMessage(msg) {
				return nil
			}
			if msg.AutomaticForward {
				return s.HandleDiscussionForward(ctx, msg)
			}
			s.clearPending(msg.Chat.ID)
			return fn(ctx, msg, c.Args())
		}
	}
	help := func(ctx context.Context, msg *tele.Message, _ []string) error {
		return s.sendMessageMarkup(ctx, msg.Chat.ID, s.t("help.text"), int64(msg.ID), removeKeyboardMarkup())
	}
	sendChatID := func(ctx context.Context, msg *tele.Message, _ []string) error {
		return s.reply(ctx, msg, fmt.Sprintf("chat_id: <code>%d</code>", msg.Chat.ID))
	}
	presets := func(ctx context.Context, msg *tele.Message, _ []string) error {
		return s.sendPresetsPanel(ctx, msg.Chat.ID, int64(msg.ID), "")
	}
	settings := func(ctx context.Context, msg *tele.Message, _ []string) error {
		return s.sendSettingsPanel(ctx, msg.Chat.ID, int64(msg.ID))
	}
	cancel := func(ctx context.Context, msg *tele.Message, _ []string) error {
		return s.reply(ctx, msg, s.t("common.cancelled"))
	}
	refresh := func(ctx context.Context, msg *tele.Message, _ []string) error {
		return s.handleRefresh(ctx, msg)
	}

	b.Handle("/start", command(help))
	b.Handle("/help", command(help))
	b.Handle("/id", command(sendChatID))
	b.Handle("/presets", command(presets))
	b.Handle("/pick", command(s.handlePick))
	b.Handle("/lang", command(s.handleLang))
	b.Handle("/save", command(s.handleSave))
	b.Handle("/schedule", command(s.handleSchedule))
	b.Handle("/settings", command(settings))
	b.Handle("/cancel", command(cancel))
	b.Handle("/tagdict", command(s.handleTagDict))
	b.Handle("/refresh", command(refresh))
}
