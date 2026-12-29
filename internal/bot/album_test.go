package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/settings"
)

func multiPageArt(id int, pages int, tags ...string) model.Artwork {
	a := makeArt(id, tags...)
	a.Pages = make([]model.Page, pages)
	for i := 0; i < pages; i++ {
		a.Pages[i] = model.Page{
			PhotoURL:    fmt.Sprintf("https://img.example/%d_p%d_large.jpg", id, i+1),
			OriginalURL: fmt.Sprintf("https://img.example/%d_p%d_orig.jpg", id, i+1),
		}
	}
	return a
}

func TestPhotoAlbumAndSplitOverTenPages(t *testing.T) {
	env := newTestEnv(t, directCfg)
	if _, err := env.settings.Update(func(st *settings.Settings) error { st.Limit = 0; return nil }); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 2 pages -> one photo album with caption once
	art := multiPageArt(40, 2, "百合")
	env.src.searchWorks = []model.Artwork{art}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合"))
	recs := env.msg.records()
	if len(recs) != 1 || recs[0].kind != "album_photo" {
		t.Fatalf("2-page photo mode should send one photo album, got %+v", recs)
	}
	if len(recs[0].items) != 2 || recs[0].items[0].Kind != "photo" || recs[0].items[1].Kind != "photo" {
		t.Fatalf("album items=%+v", recs[0].items)
	}
	wantCaption := `<b><a href="https://www.pixiv.net/artworks/40">T40</a></b>` + "\n作者: <a href=\"https://www.pixiv.net/users/5\">Author</a>\n#百合"
	if recs[0].caption != wantCaption {
		t.Fatalf("album caption=%q want %q", recs[0].caption, wantCaption)
	}
	if env.msg.albumCall != 1 || env.msg.photoCall != 0 {
		t.Fatalf("albumCalls=%d photoCalls=%d", env.msg.albumCall, env.msg.photoCall)
	}
	joined := strings.Join(env.dl.urls, ",")
	if !strings.Contains(joined, "40_p1_orig.jpg") || !strings.Contains(joined, "40_p2_orig.jpg") {
		t.Fatalf("photo mode should download OriginalURL urls, got %v", env.dl.urls)
	}
	if len(env.msg.messages) != 1 || !strings.Contains(env.msg.messages[0], "发送: 2 页") {
		t.Fatalf("feedback=%v", env.msg.messages)
	}

	// 12 pages -> split into 10 + 2 albums; caption only on the first album
	clearMsgs(env)
	env.dl.urls = nil
	big := multiPageArt(41, 12, "百合")
	env.src.searchWorks = []model.Artwork{big}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合"))
	recs = env.msg.records()
	if len(recs) != 2 || recs[0].kind != "album_photo" || recs[1].kind != "album_photo" {
		t.Fatalf("12 pages should split into 2 albums, got %+v", recs)
	}
	if len(recs[0].items) != 10 || len(recs[1].items) != 2 {
		t.Fatalf("chunk sizes=%d,%d want 10,2", len(recs[0].items), len(recs[1].items))
	}
	if recs[0].caption == "" || recs[1].caption != "" {
		t.Fatalf("caption should only be on first album: %q / %q", recs[0].caption, recs[1].caption)
	}
	if env.msg.albumCall != 2 || len(env.dl.urls) != 12 {
		t.Fatalf("albumCalls=%d downloads=%d", env.msg.albumCall, len(env.dl.urls))
	}
	if len(env.msg.messages) != 1 || !strings.Contains(env.msg.messages[0], ">T41<") ||
		!strings.Contains(env.msg.messages[0], "发送: 12 页") {
		t.Fatalf("feedback for split album=%v", env.msg.messages)
	}
	if len(env.msg.replies) != 1 || env.msg.replies[0] == 0 {
		t.Fatalf("feedback should reply to first album message: %v", env.msg.replies)
	}
}

func TestAlbumSendFailureRetryAndSkipPage(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	art := multiPageArt(42, 2, "百合")
	env.src.searchWorks = []model.Artwork{art}

	// album fails once, succeeds on retry -> history recorded, feedback sent
	calls := 0
	env.msg.albumHook = func(call int, cap, kind string) error {
		calls++
		if calls == 1 {
			return fmt.Errorf("temporary failure")
		}
		return nil
	}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合"))
	if len(env.msg.records()) != 1 || env.msg.albumCall != 2 {
		t.Fatalf("album retry failed: records=%+v albumCalls=%d", env.msg.records(), env.msg.albumCall)
	}
	if _, ok := env.hist.LastSent(42); !ok {
		t.Fatal("artwork should be recorded after retry success")
	}

	// download failure on one page of a 3-page work -> remaining 2 still form an album
	clearMsgs(env)
	art3 := multiPageArt(43, 3, "百合")
	env.src.searchWorks = []model.Artwork{art3}
	env.msg.albumHook = nil
	env.dl.failURLs = map[string]int{"https://img.example/43_p2_orig.jpg": 2}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合"))
	recs := env.msg.records()
	if len(recs) != 1 || recs[0].kind != "album_photo" || len(recs[0].items) != 2 {
		t.Fatalf("failed page should be skipped, remaining 2 form album: %+v", recs)
	}
	if len(env.msg.messages) != 1 || !strings.Contains(env.msg.messages[0], "发送: 2 页") ||
		!strings.Contains(env.msg.messages[0], "失败: 1 页") {
		t.Fatalf("feedback should mention sent/failed pages: %v", env.msg.messages)
	}
}

func TestUgoiraIsSkippedByPick(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	ugo := makeArt(50, "百合")
	ugo.Type = "ugoira"
	normal := makeArt(51, "百合")
	env.src.searchWorks = []model.Artwork{ugo, normal}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 百合"))
	recs := env.msg.records()
	if len(recs) != 1 || !strings.Contains(recs[0].caption, "T51") {
		t.Fatalf("ugoira should be skipped and normal artwork sent: %+v", recs)
	}
	if _, ok := env.hist.LastSent(50); ok {
		t.Fatal("ugoira must not be recorded as sent")
	}
}
