package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/telegram"
)

func TestLastQueryPersistsAcrossRestart(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	path := filepath.Join(env.dir, "tagbot_last_query.json")
	if err := env.svc.LoadLastQuery(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file should not exist before first query: %v", err)
	}
	env.src.searchWorks = []model.Artwork{makeArt(1, "百合", "校园"), makeArt(2, "百合")}
	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 百合 校园 -风景")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("last query file should be saved: %v", err)
	}

	// Simulate a fresh process: new service, load persisted last query, reroll.
	fresh := newTestEnv(t, directCfg)
	if err := fresh.svc.LoadLastQuery(path); err != nil {
		t.Fatal(err)
	}
	fresh.src.searchWorks = []model.Artwork{makeArt(1, "百合", "校园"), makeArt(2, "百合")}
	if err := fresh.svc.HandleCallbackQuery(ctx, adminCallback("pick:again")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fresh.src.lastSearchTags, ","); got != "百合,校园" {
		t.Fatalf("reroll after restart used tags=%q", got)
	}
	last, ok := fresh.svc.getLastQuery(100)
	if !ok || len(last.ExcludeTags) != 1 || last.ExcludeTags[0] != "风景" {
		t.Fatalf("last query not restored: ok=%v last=%+v", ok, last)
	}
}

func TestHistoricalFeedbackRerollUsesOwnQuery(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	path := filepath.Join(env.dir, "tagbot_last_query.json")
	if err := env.svc.LoadLastQuery(path); err != nil {
		t.Fatal(err)
	}
	env.src.searchWorks = []model.Artwork{makeArt(1, "百合", "校园")}
	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 百合")); err != nil {
		t.Fatal(err)
	}
	firstFeedbackID := env.msg.lastRichMessageID()
	if firstFeedbackID == 0 {
		t.Fatal("first feedback message id missing")
	}
	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 校园")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(env.src.lastSearchTags, ","); got != "校园" {
		t.Fatalf("second pick tags=%q", got)
	}

	clickAgain := func(svc *Service, msgID int64) {
		t.Helper()
		cq := &telegram.CallbackQuery{
			ID:      "cb-again",
			From:    &telegram.User{ID: 100},
			Message: &telegram.Message{MessageID: msgID, Chat: telegram.Chat{ID: 100, Type: "private"}},
			Data:    "pick:again",
		}
		if err := svc.HandleCallbackQuery(ctx, cq); err != nil {
			t.Fatal(err)
		}
	}

	clickAgain(env.svc, firstFeedbackID)
	if got := strings.Join(env.src.lastSearchTags, ","); got != "百合" {
		t.Fatalf("historical reroll should use first message query 百合, got %q", got)
	}
	if last, ok := env.svc.getLastQuery(100); !ok || strings.Join(last.Tags, ",") != "校园" {
		t.Fatalf("historical reroll must not overwrite lastQuery: ok=%v last=%+v", ok, last)
	}
	if _, err := os.Stat(filepath.Join(env.dir, "tagbot_feedback_queries.json")); err != nil {
		t.Fatalf("feedback query file should be saved: %v", err)
	}

	// Restart: the historical message still rerolls its own query.
	fresh := newTestEnv(t, directCfg)
	if err := fresh.svc.LoadLastQuery(path); err != nil {
		t.Fatal(err)
	}
	fresh.src.searchWorks = []model.Artwork{makeArt(1, "百合", "校园")}
	clickAgain(fresh.svc, firstFeedbackID)
	if got := strings.Join(fresh.src.lastSearchTags, ","); got != "百合" {
		t.Fatalf("reroll after restart should use historical query 百合, got %q", got)
	}

	// Old feedback messages without stored query fall back to lastQuery.
	clickAgain(fresh.svc, 99999)
	if got := strings.Join(fresh.src.lastSearchTags, ","); got != "校园" {
		t.Fatalf("unknown message should fall back to lastQuery 校园, got %q", got)
	}
}

func TestLoadLastQueryMissingAndCorrupt(t *testing.T) {
	env := newTestEnv(t, directCfg)
	path := filepath.Join(env.dir, "missing.json")
	if err := env.svc.LoadLastQuery(path); err != nil {
		t.Fatalf("missing file should be ok: %v", err)
	}
	corrupt := filepath.Join(env.dir, "corrupt.json")
	if err := os.WriteFile(corrupt, []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := env.svc.LoadLastQuery(corrupt); err == nil {
		t.Fatal("corrupt file should return error")
	}
}
