package bot

import (
	"context"
	"errors"
	"strconv"

	tele "gopkg.in/telebot.v4"
)

func replyToMessage(replyTo int64) *tele.Message {
	if replyTo <= 0 {
		return nil
	}
	return &tele.Message{ID: int(replyTo)}
}

func (s *Service) sendMessage(ctx context.Context, chatID int64, text string, replyTo int64) error {
	return s.sendMessageMarkup(ctx, chatID, text, replyTo, nil)
}

func (s *Service) sendMessageMarkup(ctx context.Context, chatID int64, text string, replyTo int64, markup *tele.ReplyMarkup) error {
	opts := &tele.SendOptions{
		ParseMode:             tele.ModeHTML,
		DisableWebPagePreview: true,
	}
	if replyTo > 0 {
		opts.ReplyTo = replyToMessage(replyTo)
	}
	if markup != nil {
		opts.ReplyMarkup = markup
	}
	_, err := s.bot.Send(tele.ChatID(chatID), text, opts)
	return err
}

func (s *Service) sendRichMessage(ctx context.Context, chatID int64, html string, replyTo int64, markup *tele.ReplyMarkup) (int64, error) {
	opts := &tele.SendOptions{}
	if replyTo > 0 {
		opts.ReplyTo = replyToMessage(replyTo)
	}
	if markup != nil {
		opts.ReplyMarkup = markup
	}
	msg, err := s.bot.Send(tele.ChatID(chatID), &tele.InputRichMessage{HTML: html}, opts)
	if err != nil {
		return 0, err
	}
	if msg == nil {
		return 0, nil
	}
	return int64(msg.ID), nil
}

func (s *Service) editRichMessage(ctx context.Context, chatID, msgID int64, html string, markup *tele.ReplyMarkup) error {
	stored := tele.StoredMessage{
		MessageID: strconv.FormatInt(msgID, 10),
		ChatID:    chatID,
	}
	var opts []interface{}
	if markup != nil {
		opts = append(opts, &tele.SendOptions{ReplyMarkup: markup})
	}
	_, err := s.bot.Edit(stored, &tele.InputRichMessage{HTML: html}, opts...)
	return err
}

func (s *Service) sendPhoto(ctx context.Context, chatID int64, photoPath, caption string, replyTo int64) (int64, error) {
	opts := &tele.SendOptions{}
	if caption != "" {
		opts.ParseMode = tele.ModeHTML
	}
	if replyTo > 0 {
		opts.ReplyTo = replyToMessage(replyTo)
	}
	msg, err := s.bot.Send(tele.ChatID(chatID), &tele.Photo{
		File:    tele.FromDisk(photoPath),
		Caption: caption,
	}, opts)
	if err != nil {
		return 0, err
	}
	if msg == nil {
		return 0, nil
	}
	return int64(msg.ID), nil
}

func (s *Service) sendDocument(ctx context.Context, chatID int64, filePath, fileName, caption string, replyTo int64) (int64, error) {
	opts := &tele.SendOptions{}
	if caption != "" {
		opts.ParseMode = tele.ModeHTML
	}
	if replyTo > 0 {
		opts.ReplyTo = replyToMessage(replyTo)
	}
	doc := &tele.Document{
		File:     tele.FromDisk(filePath),
		Caption:  caption,
		FileName: fileName,
	}
	msg, err := s.bot.Send(tele.ChatID(chatID), doc, opts)
	if err != nil {
		return 0, err
	}
	if msg == nil {
		return 0, nil
	}
	return int64(msg.ID), nil
}

func (s *Service) sendAlbum(ctx context.Context, chatID int64, album tele.Album, caption string, replyTo int64) (int64, error) {
	opts := &tele.SendOptions{}
	if caption != "" {
		album.SetCaption(caption)
		opts.ParseMode = tele.ModeHTML
	}
	if replyTo > 0 {
		opts.ReplyTo = replyToMessage(replyTo)
	}
	msgs, err := s.bot.SendAlbum(tele.ChatID(chatID), album, opts)
	if err != nil {
		return 0, err
	}
	if len(msgs) == 0 {
		return 0, errors.New("Telegram sendMediaGroup returned no messages")
	}
	return int64(msgs[0].ID), nil
}
