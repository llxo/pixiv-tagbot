package bot

import (
	"context"
	"strings"
	"testing"

	"pixiv-tagbot/internal/model"
)

func TestSearchCandidateCache(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	env.svc.searchCacheTTL = 10 * 60 * 1e9 // 10m
	env.src.searchWorks = []model.Artwork{makeArt(1, "百合"), makeArt(2, "百合")}

	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))
	if len(env.msg.records()) != 1 {
		t.Fatalf("first pick failed")
	}
	callsAfterFirst := len(env.msg.records())

	// Second pick with same query must hit cache: source SearchByTags not needed.
	beforeTags := append([]string(nil), env.src.lastSearchTags...)
	env.src.searchWorks = []model.Artwork{makeArt(99, "百合")} // would change result if refetched
	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))
	if strings.Join(env.src.lastSearchTags, ",") != strings.Join(beforeTags, ",") {
		t.Fatalf("unexpected source tags")
	}
	recs := env.msg.records()
	if len(recs) != callsAfterFirst+1 {
		t.Fatalf("second pick should succeed from cache, records=%d", len(recs))
	}
	if !strings.Contains(env.msg.messages[len(env.msg.messages)-1], "候选: 2") {
		t.Fatalf("cache should keep original candidate pool (2), feedback=%q", env.msg.lastMessage())
	}
	// /refresh forces cache expiry: next pick queries source again.
	clearMsgs(env)
	if err := env.svc.HandleMessage(ctx, adminMsg("/refresh")); err != nil {
		t.Fatal(err)
	}
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "已清空候选缓存") {
		t.Fatalf("refresh reply=%q", msg)
	}
	clearMsgs(env)
	env.src.lastSearchTags = nil
	env.src.searchWorks = []model.Artwork{makeArt(98, "百合")}
	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 百合")); err != nil {
		t.Fatal(err)
	}
	if strings.Join(env.src.lastSearchTags, ",") != "百合" {
		t.Fatalf("refresh should force refetch, tags=%v", env.src.lastSearchTags)
	}
	recs = env.msg.records()
	if len(recs) == 0 || !strings.Contains(recs[len(recs)-1].caption, "T98") {
		t.Fatalf("refetched artwork should be used, records=%+v", recs)
	}

	// Different query key misses cache and calls source.
	van := makeArt(3, "風景")
	env.src.searchWorks = []model.Artwork{van}
	env.src.lastSearchTags = nil
	_ = env.svc.HandleMessage(ctx, adminMsg("風景"))
	if strings.Join(env.src.lastSearchTags, ",") != "風景" {
		t.Fatalf("new query should refetch, tags=%v", env.src.lastSearchTags)
	}
}
