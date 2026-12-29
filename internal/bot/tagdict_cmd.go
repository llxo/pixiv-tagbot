package bot

import (
	"context"
	"errors"
	"runtime/debug"
	"strings"

	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/tagdict"
	"pixiv-tagbot/internal/telegram"
)

const (
	tagdictDownloadCallback = "tagdict:download"
	tagdictRebuildCallback  = "tagdict:rebuild"
	tagdictRestoreCallback  = "tagdict:restore"
)

func (s *Service) tagdictPanelHTML(note string) string {
	var b strings.Builder
	if note != "" {
		b.WriteString("<p>" + escapeHTML(note) + "</p>\n")
	}
	b.WriteString("<h4>" + s.t("tagdict.title") + "</h4>\n")
	if s.learn == nil {
		b.WriteString("<p>" + s.t("tagdict.disabled") + "</p>\n")
		return b.String()
	}
	queries, hits, tags := s.learn.Stats()
	dictCount := 0
	if d := s.getTagDict(); d != nil {
		dictCount = d.Len()
	}
	b.WriteString(l10n.T(s.lang(), "tagdict.stats", map[string]any{
		"Queries": queries, "Hits": hits, "Tags": tags, "Dict": dictCount,
	}) + "\n")
	b.WriteString("<p><tg-button type=\"callback_data\" data=\"" + tagdictDownloadCallback + "\">" + escapeHTML(s.t("tagdict.download_btn")) + "</tg-button> " +
		"<tg-button type=\"callback_data\" data=\"" + tagdictRebuildCallback + "\">" + escapeHTML(s.t("tagdict.rebuild_btn")) + "</tg-button> " +
		"<tg-button type=\"callback_data\" data=\"" + tagdictRestoreCallback + "\">" + escapeHTML(s.t("tagdict.restore_btn")) + "</tg-button></p>")
	return b.String()
}

func (s *Service) sendTagDictPanel(ctx context.Context, chatID, replyTo int64, note string) error {
	_, err := s.msg.SendRichMessage(ctx, chatID, s.tagdictPanelHTML(note), replyTo, "")
	return err
}

func (s *Service) editTagDictPanel(ctx context.Context, chatID, msgID int64, note string) error {
	return s.msg.EditRichMessageText(ctx, chatID, msgID, s.tagdictPanelHTML(note), "")
}

func (s *Service) sendTagDictResult(ctx context.Context, chatID, replyTo int64, text string) error {
	_, err := s.msg.SendRichMessage(ctx, chatID, "<p>"+escapeHTML(text)+"</p>", replyTo, "")
	return err
}

func (s *Service) handleTagDict(ctx context.Context, msg *telegram.Message, args []string) error {
	if s.learn == nil {
		return s.sendTagDictResult(ctx, msg.Chat.ID, msg.MessageID, s.t("tagdict.disabled"))
	}
	if len(args) == 0 {
		return s.sendTagDictPanel(ctx, msg.Chat.ID, msg.MessageID, "")
	}
	if len(args) == 1 {
		switch strings.ToLower(args[0]) {
		case "download":
			note, err := s.downloadTagDict(ctx)
			if err != nil {
				return s.sendTagDictResult(ctx, msg.Chat.ID, msg.MessageID, s.tf("tagdict.download_failed", map[string]any{"Err": err.Error()}))
			}
			return s.sendTagDictResult(ctx, msg.Chat.ID, msg.MessageID, note)
		case "rebuild":
			note, err := s.rebuildTagDict()
			if err != nil {
				return s.sendTagDictResult(ctx, msg.Chat.ID, msg.MessageID, s.tf("tagdict.rebuild_failed", map[string]any{"Err": err.Error()}))
			}
			return s.sendTagDictResult(ctx, msg.Chat.ID, msg.MessageID, note)
		case "restore":
			note, err := s.restoreTagDict()
			if err != nil {
				return s.sendTagDictResult(ctx, msg.Chat.ID, msg.MessageID, s.tf("tagdict.restore_failed", map[string]any{"Err": err.Error()}))
			}
			return s.sendTagDictResult(ctx, msg.Chat.ID, msg.MessageID, note)
		}
	}
	return s.sendTagDictResult(ctx, msg.Chat.ID, msg.MessageID, s.t("tagdict.usage"))
}

func (s *Service) handleTagDictCallback(ctx context.Context, chatID, msgID int64, data string) error {
	if s.learn == nil {
		return s.sendTagDictResult(ctx, chatID, msgID, s.t("tagdict.disabled"))
	}
	switch data {
	case tagdictDownloadCallback:
		note, err := s.downloadTagDict(ctx)
		if err != nil {
			return s.sendTagDictResult(ctx, chatID, msgID, s.tf("tagdict.download_failed", map[string]any{"Err": err.Error()}))
		}
		return s.sendTagDictResult(ctx, chatID, msgID, note)
	case tagdictRebuildCallback:
		note, err := s.rebuildTagDict()
		if err != nil {
			return s.sendTagDictResult(ctx, chatID, msgID, s.tf("tagdict.rebuild_failed", map[string]any{"Err": err.Error()}))
		}
		return s.sendTagDictResult(ctx, chatID, msgID, note)
	case tagdictRestoreCallback:
		note, err := s.restoreTagDict()
		if err != nil {
			return s.sendTagDictResult(ctx, chatID, msgID, s.tf("tagdict.restore_failed", map[string]any{"Err": err.Error()}))
		}
		return s.sendTagDictResult(ctx, chatID, msgID, note)
	}
	return nil
}

func (s *Service) rebuildTagDict() (string, error) {
	path := s.tagDictFile()
	if path == "" {
		return "", errors.New(s.t("tagdict.no_path"))
	}
	res, err := s.learn.Rebuild(path)
	if err != nil {
		return "", err
	}
	if s.tagDictEnabled() {
		dict, err := tagdict.Load(path)
		if err != nil {
			return "", errors.New(s.tf("tagdict.regenerate_reload_failed", map[string]any{"Total": res.Total, "Err": err.Error()}))
		}
		s.SetTagDict(dict)
	}
	debug.FreeOSMemory()
	return s.tf("tagdict.rebuilt", map[string]any{"Total": res.Total}), nil
}

func (s *Service) restoreTagDict() (string, error) {
	path := s.tagDictFile()
	if path == "" {
		return "", errors.New(s.t("tagdict.no_path"))
	}
	total, err := s.learn.RestoreDictionary(path)
	if err != nil {
		return "", err
	}
	if s.tagDictEnabled() {
		dict, err := tagdict.Load(path)
		if err != nil {
			return "", errors.New(s.tf("tagdict.restore_reload_failed", map[string]any{"Total": total, "Err": err.Error()}))
		}
		s.SetTagDict(dict)
	}
	debug.FreeOSMemory()
	return s.tf("tagdict.restored", map[string]any{"Total": total}), nil
}
