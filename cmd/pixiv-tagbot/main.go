package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata"

	tele "gopkg.in/telebot.v4"

	"pixiv-tagbot/internal/bot"
	"pixiv-tagbot/internal/config"
	"pixiv-tagbot/internal/downloader"
	"pixiv-tagbot/internal/history"
	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/pixivapi"
	"pixiv-tagbot/internal/settings"
	"pixiv-tagbot/internal/taglearn"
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
	tg, err := tele.NewBot(tele.Settings{
		Token:       env.BotToken,
		URL:         env.APIURL,
		Synchronous: true,
		Poller:      &backoffPoller{logger: logger, timeout: 30 * time.Second},
		OnError: func(err error, c tele.Context) {
			logger.Error("telegram handler failed", "err", err)
		},
	})
	if err != nil {
		return err
	}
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

	_ = tg.SetCommands(bot.BotCommands(l10n.FromSettings(settingsStore.Get().Language)))

	dispatchMessage := func(c tele.Context) error {
		msg := c.Message()
		if msg == nil {
			return nil
		}
		if msg.AutomaticForward {
			if err := svc.HandleDiscussionForward(ctx, msg); err != nil {
				logger.Error("failed to handle discussion forward", "err", err)
			}
			return nil
		}
		if err := svc.HandleMessage(ctx, msg); err != nil {
			logger.Error("failed to handle message", "err", err)
		}
		return nil
	}
	tg.Handle(tele.OnText, dispatchMessage)
	tg.Handle(tele.OnMedia, dispatchMessage)
	tg.Handle(tele.OnCallback, func(c tele.Context) error {
		if err := svc.HandleCallbackQuery(ctx, c.Callback()); err != nil {
			logger.Error("failed to handle callback query", "err", err)
		}
		return nil
	})

	logger.Info("pixiv-tagbot started", "admin_id", env.AdminID, "presets", len(cfg.PresetList()), "presets_file", env.PresetsFile)
	go func() {
		<-ctx.Done()
		tg.Stop()
	}()
	tg.Start()
	return nil
}
