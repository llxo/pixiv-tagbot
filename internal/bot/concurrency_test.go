package bot

import (
	"context"
	"testing"
	"time"

	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/settings"
)

func TestConcurrentPageDownloads(t *testing.T) {
	env := newTestEnv(t, directCfg)
	if _, err := env.settings.Update(func(st *settings.Settings) error { st.Limit = 0; return nil }); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	env.dl.delay = 40 * time.Millisecond

	art := multiPageArt(90, 6, "百合")
	env.src.searchWorks = []model.Artwork{art}
	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))

	env.dl.mu.Lock()
	maxActive := env.dl.maxActive
	dlCount := len(env.dl.urls)
	env.dl.mu.Unlock()
	if dlCount != 6 {
		t.Fatalf("downloaded pages=%d want 6", dlCount)
	}
	if maxActive < 2 || maxActive > downloadConcurrency {
		t.Fatalf("page download concurrency=%d want 2..%d", maxActive, downloadConcurrency)
	}
	recs := env.msg.records()
	if len(recs) != 1 || recs[0].kind != "album_photo" || len(recs[0].items) != 6 {
		t.Fatalf("expected one 6-item photo album, got %+v", recs)
	}
}

func TestBothModeDownloadsOnceAndUploadsPhotoThenDocument(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	if _, err := env.settings.Update(func(st *settings.Settings) error { st.Send = settings.SendBoth; st.Limit = 0; return nil }); err != nil {
		t.Fatal(err)
	}
	env.dl.delay = 50 * time.Millisecond
	art := multiPageArt(91, 4, "百合")
	env.src.searchWorks = []model.Artwork{art}
	_ = env.svc.HandleMessage(ctx, adminMsg("百合"))

	env.dl.mu.Lock()
	maxActive := env.dl.maxActive
	dlCount := len(env.dl.urls)
	env.dl.mu.Unlock()
	if dlCount != 4 {
		t.Fatalf("both mode should download each original page once, got %d", dlCount)
	}
	if maxActive < 2 || maxActive > downloadConcurrency {
		t.Fatalf("both mode page downloads should stay concurrent: maxActive=%d", maxActive)
	}
	recs := env.msg.records()
	if len(recs) != 2 || recs[0].kind != "album_photo" || recs[1].kind != "album_document" {
		t.Fatalf("uploads must stay photo-first then document: %+v", recs)
	}
	for i := range recs[0].items {
		if recs[0].items[i].FileName == "" || recs[0].items[i].FileName != recs[1].items[i].FileName {
			t.Fatalf("both uploads should reuse the same downloaded file: %+v vs %+v", recs[0].items[i], recs[1].items[i])
		}
	}
}
