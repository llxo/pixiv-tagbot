package bot

import (
	"context"
	"errors"
	"net/http"
	"runtime/debug"
	"time"

	"pixiv-tagbot/internal/tagdict"
	"pixiv-tagbot/internal/taglearn"
)

var (
	tagDictSourceURL  = "https://github.com/ffdkj/Pixiv_Tag-Chinese-English-Translation-Table/releases/latest/download/pixiv_tags.json"
	tagDictHTTPClient = &http.Client{Timeout: 2 * time.Minute}
)

func (s *Service) downloadTagDict(ctx context.Context) (string, error) {
	path := s.tagDictFile()
	if path == "" {
		return "", errors.New(s.t("tagdict.no_path"))
	}
	entries, err := tagdict.Download(ctx, tagDictHTTPClient, tagDictSourceURL)
	if err != nil {
		return "", err
	}
	total, err := taglearn.InstallDictionary(path, entries)
	if err != nil {
		return "", err
	}
	if s.tagDictEnabled() {
		dict, err := tagdict.Load(path)
		if err != nil {
			return "", errors.New(s.tf("tagdict.download_reload_failed", map[string]any{"Total": total, "Err": err.Error()}))
		}
		s.SetTagDict(dict)
	}
	debug.FreeOSMemory()
	return s.tf("tagdict.downloaded", map[string]any{"Total": total}), nil
}
