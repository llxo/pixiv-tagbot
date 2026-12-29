package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata"

	"pixiv-tagbot/internal/bot"
	"pixiv-tagbot/internal/config"
	"pixiv-tagbot/internal/downloader"
	"pixiv-tagbot/internal/history"
	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/pixivapi"
	"pixiv-tagbot/internal/settings"
	"pixiv-tagbot/internal/taglearn"
	"pixiv-tagbot/internal/telegram"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger); err != nil {
		logger.Error("startup failed", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	env, err := config.LoadEnv()
	if err != nil {
		return err
	}
	cfg, err := config.LoadPresets(env.PresetsFile)
	if err != nil {
		return err
	}
	hist, err := history.Load(env.HistoryFile)
	if err != nil {
		return err
	}
	settingsStore, err := settings.Load(env.SettingsFile)
	if err != nil {
		return err
	}
	pixivClient, err := pixivapi.NewClient(env.PixivRefreshToken, env.PixivTokenFile)
	if err != nil {
		return err
	}
	tg := telegram.NewBot(env.BotToken, env.APIURL)
	dl := downloader.New()

	svc := bot.NewService(cfg, env.PresetsFile, env.AdminID, hist, settingsStore, pixivClient, tg, dl, logger)
	svc.SetPublishTargets(env.ChannelID, env.CommentGroupID)
	if err := svc.LoadLastQuery(env.LastQueryFile); err != nil {
		logger.Warn("failed to load last query", "file", env.LastQueryFile, "err", err)
	}
	pendingPublishFile := filepath.Join(filepath.Dir(env.LastQueryFile), "tagbot_pending_publish.json")
	if err := svc.LoadPendingPublish(pendingPublishFile); err != nil {
		logger.Warn("failed to load pending publish records", "file", pendingPublishFile, "err", err)
	}
	svc.SetTagDictPath(env.TagDictFile)
	if entries, loaded, err := svc.ApplyTagDictLanguage(); err != nil {
		logger.Warn("tag dictionary not loaded; Chinese tags will be searched as-is", "file", env.TagDictFile, "err", err)
	} else if loaded {
		logger.Info("tag dictionary loaded", "file", env.TagDictFile, "entries", entries)
	} else {
		logger.Info("tag dictionary skipped for non-Chinese UI language", "file", env.TagDictFile)
	}
	if learn, err := taglearn.Load(env.TagLearnFile); err != nil {
		logger.Warn("tag learning records not loaded", "file", env.TagLearnFile, "err", err)
	} else {
		svc.SetTagLearn(learn)
		logger.Info("tag learning records loaded", "file", env.TagLearnFile)
	}
	if err := svc.StartScheduler(); err != nil {
		return err
	}
	defer svc.StopScheduler()
	svc.StartPresetWatcher()
	defer svc.StopPresetWatcher()
	defer svc.CleanupPendingTemps()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	_ = tg.SetMyCommands(ctx, bot.BotCommands(l10n.FromSettings(settingsStore.Get().Language)))

	logger.Info("pixiv-tagbot started", "admin_id", env.AdminID, "presets", len(cfg.PresetList()), "presets_file", env.PresetsFile)
	var offset int64
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return nil
		}
		updates, err := tg.GetUpdates(ctx, offset, 30)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return nil
			}
			logger.Error("telegram polling failed", "err", err, "retry_in", backoff.String())
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
			continue
		}
		backoff = time.Second
		for _, u := range updates {
			if u.UpdateID >= offset {
				offset = u.UpdateID + 1
			}
			if u.CallbackQuery != nil {
				if err := svc.HandleCallbackQuery(ctx, u.CallbackQuery); err != nil {
					logger.Error("failed to handle callback query", "err", err)
				}
				continue
			}
			if u.Message == nil {
				continue
			}
			if u.Message.IsAutomaticForward {
				if err := svc.HandleDiscussionForward(ctx, u.Message); err != nil {
					logger.Error("failed to handle discussion forward", "err", err)
				}
				continue
			}
			if err := svc.HandleMessage(ctx, u.Message); err != nil {
				logger.Error("failed to handle message", "err", err)
			}
		}
	}
}
