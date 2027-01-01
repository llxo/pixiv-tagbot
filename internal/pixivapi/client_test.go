package pixivapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/txperl/pixivgo"
)

type fakeClock struct {
	now    time.Time
	sleeps []time.Duration
}

func (f *fakeClock) Now() time.Time { return f.now }
func (f *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if d > 0 {
		f.sleeps = append(f.sleeps, d)
		f.now = f.now.Add(d)
	}
	return nil
}

type fakeAPI struct {
	searchCalls []pixivgo.SearchIllustParams
	userCalls   []pixivgo.UserIllustsParams
	detailCalls []pixivgo.IllustDetailParams
	searchFn    func(ctx context.Context, p pixivgo.SearchIllustParams) (*pixivgo.SearchIllustrations, error)
	userFn      func(ctx context.Context, p pixivgo.UserIllustsParams) (*pixivgo.UserIllustrations, error)
	detailFn    func(ctx context.Context, p pixivgo.IllustDetailParams) (*pixivgo.IllustDetailResponse, error)
	authFn      func(ctx context.Context, rt string) (*pixivgo.AuthResponse, error)
	setAuths    [][2]string
	authCalls   int
}

func (f *fakeAPI) Auth(ctx context.Context, rt string) (*pixivgo.AuthResponse, error) {
	f.authCalls++
	if f.authFn != nil {
		return f.authFn(ctx, rt)
	}
	return &pixivgo.AuthResponse{AccessToken: "access", RefreshToken: rt, ExpiresIn: 3600}, nil
}

func (f *fakeAPI) SearchIllust(ctx context.Context, p pixivgo.SearchIllustParams) (*pixivgo.SearchIllustrations, error) {
	f.searchCalls = append(f.searchCalls, p)
	return f.searchFn(ctx, p)
}

func (f *fakeAPI) UserIllusts(ctx context.Context, p pixivgo.UserIllustsParams) (*pixivgo.UserIllustrations, error) {
	f.userCalls = append(f.userCalls, p)
	return f.userFn(ctx, p)
}

func (f *fakeAPI) IllustDetail(ctx context.Context, p pixivgo.IllustDetailParams) (*pixivgo.IllustDetailResponse, error) {
	f.detailCalls = append(f.detailCalls, p)
	if f.detailFn != nil {
		return f.detailFn(ctx, p)
	}
	return &pixivgo.IllustDetailResponse{}, nil
}

func (f *fakeAPI) SetAuth(accessToken string, refreshToken string) {
	f.setAuths = append(f.setAuths, [2]string{accessToken, refreshToken})
}

func strPtr(s string) *string { return &s }

func testClient(api *fakeAPI, clk *fakeClock, tokenFile string) *Client {
	c := &Client{
		api:          api,
		tokenFile:    tokenFile,
		refreshToken: "rt",
		accessToken:  "initial-access",
		expiresAt:    clk.now.Add(time.Hour),
		interval:     DefaultInterval,
		now:          clk.Now,
		sleep:        clk.Sleep,
	}
	api.SetAuth(c.accessToken, c.refreshToken)
	return c
}

func TestConvertIllustrationSingleAndMultiPage(t *testing.T) {
	single := pixivgo.IllustrationInfo{
		ID:             101,
		Type:           "illust",
		Title:          "title",
		TotalBookmarks: 123,
		TotalView:      456,
		CreateDate:     "2026-11-10T15:19:00+09:00",
		XRestrict:      1,
		IllustAIType:   2,
		User:           pixivgo.UserInfo{ID: 9, Name: "author"},
		Tags: []pixivgo.IllustrationTag{
			{Name: "風景", TranslatedName: strPtr("landscape")},
			{Name: "no_translation"},
		},
		ImageUrls:      pixivgo.ImageUrls{Large: "large", Medium: "med"},
		MetaSinglePage: pixivgo.MetaSinglePage{OriginalImageURL: strPtr("orig")},
	}
	a, ok := convertIllustration(single)
	if !ok {
		t.Fatal("single page should convert")
	}
	if a.ID != 101 || a.Type != "illust" || a.Title != "title" || a.Author != "author" || a.AuthorID != 9 ||
		a.URL != "https://www.pixiv.net/artworks/101" || a.XRestrict != 1 || a.AIType != 2 ||
		a.BookmarkCount != 123 || a.ViewCount != 456 {
		t.Fatalf("unexpected artwork: %+v", a)
	}
	if len(a.Tags) != 2 || a.Tags[0].TranslatedName != "landscape" || a.Tags[1].TranslatedName != "" {
		t.Fatalf("unexpected tags: %+v", a.Tags)
	}
	if len(a.Pages) != 1 || a.Pages[0].PhotoURL != "large" || a.Pages[0].OriginalURL != "orig" {
		t.Fatalf("unexpected pages: %+v", a.Pages)
	}
	if a.PublishedAt.IsZero() || a.PublishedAt.Format(time.RFC3339) != "2026-11-10T15:19:00+09:00" {
		t.Fatalf("unexpected published time: %v", a.PublishedAt)
	}

	multi := pixivgo.IllustrationInfo{
		ID: 202,
		MetaPages: []pixivgo.MetaPage{
			{ImageUrls: pixivgo.ImageUrls{Large: "l1", Original: strPtr("o1")}},
			{ImageUrls: pixivgo.ImageUrls{Large: "l2", Original: strPtr("o2")}},
		},
	}
	m, ok := convertIllustration(multi)
	if !ok || len(m.Pages) != 2 || m.Pages[1].OriginalURL != "o2" || m.Pages[0].PhotoURL != "l1" {
		t.Fatalf("unexpected multi pages: %+v ok=%v", m.Pages, ok)
	}

	if _, ok := convertIllustration(pixivgo.IllustrationInfo{ID: 303}); ok {
		t.Fatal("artwork without image URLs should be skipped")
	}
}

func TestSearchByTagsPaginationAndWordSyntax(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)}
	api := &fakeAPI{}
	api.searchFn = func(ctx context.Context, p pixivgo.SearchIllustParams) (*pixivgo.SearchIllustrations, error) {
		if p.SearchTarget == pixivgo.Keyword {
			// Keyword supplement: duplicate ID 2 must be dropped, ID 3 kept.
			return &pixivgo.SearchIllustrations{
				Illusts: []pixivgo.IllustrationInfo{
					{ID: 2, ImageUrls: pixivgo.ImageUrls{Large: "l2"}},
					{ID: 3, Title: "風景 星空", ImageUrls: pixivgo.ImageUrls{Large: "l3"}},
					{ID: 4, Title: "unrelated", ImageUrls: pixivgo.ImageUrls{Large: "l4"}},
				},
			}, nil
		}
		if len(api.searchCalls) == 1 {
			return &pixivgo.SearchIllustrations{
				Illusts: []pixivgo.IllustrationInfo{
					{ID: 1, ImageUrls: pixivgo.ImageUrls{Large: "l1"}, MetaSinglePage: pixivgo.MetaSinglePage{OriginalImageURL: strPtr("o1")}},
				},
				NextURL: strPtr("https://app-api.pixiv.net/v1/search/illust?word=x&offset=30"),
			}, nil
		}
		return &pixivgo.SearchIllustrations{
			Illusts: []pixivgo.IllustrationInfo{
				{ID: 2, MetaPages: []pixivgo.MetaPage{{ImageUrls: pixivgo.ImageUrls{Large: "l2", Original: strPtr("o2")}}}},
			},
		}, nil
	}
	c := testClient(api, clk, "")
	got, err := c.SearchByTags(context.Background(), []string{"風景", "星空"}, "and", 20, 500)
	if err != nil {
		t.Fatalf("SearchByTags: %v", err)
	}
	if len(got) != 3 || got[0].ID != 1 || got[1].ID != 2 || got[2].ID != 3 {
		t.Fatalf("got %+v", got)
	}
	if got[0].KeywordMatched || got[1].KeywordMatched || !got[2].KeywordMatched {
		t.Fatalf("kw flags: %v %v %v", got[0].KeywordMatched, got[1].KeywordMatched, got[2].KeywordMatched)
	}
	if len(api.searchCalls) != 3 {
		t.Fatalf("search calls=%d want 3", len(api.searchCalls))
	}
	first := api.searchCalls[0]
	if first.Word != "風景 星空" || first.SearchTarget != pixivgo.ExactMatchForTags ||
		first.Sort != pixivgo.SortDateDesc || first.Filter != pixivgo.FilterForIOS || first.Offset != nil {
		t.Fatalf("unexpected first params: %+v", first)
	}
	second := api.searchCalls[1]
	if second.Offset == nil || *second.Offset != 30 {
		t.Fatalf("second offset=%v want 30", second.Offset)
	}
	third := api.searchCalls[2]
	if third.SearchTarget != pixivgo.Keyword || third.Word != "風景 星空" || third.Offset != nil {
		t.Fatalf("unexpected keyword supplement params: %+v", third)
	}
	if len(clk.sleeps) == 0 || clk.sleeps[0] != DefaultInterval {
		t.Fatalf("expected pacing sleep %v, got %v", DefaultInterval, clk.sleeps)
	}

	// OR word syntax + maxItems stop
	api2 := &fakeAPI{}
	api2.searchFn = func(ctx context.Context, p pixivgo.SearchIllustParams) (*pixivgo.SearchIllustrations, error) {
		return &pixivgo.SearchIllustrations{
			Illusts: []pixivgo.IllustrationInfo{
				{ID: 10, ImageUrls: pixivgo.ImageUrls{Large: "l"}},
				{ID: 11, ImageUrls: pixivgo.ImageUrls{Large: "l"}},
			},
			NextURL: strPtr("https://app-api.pixiv.net/v1/search/illust?offset=30"),
		}, nil
	}
	c2 := testClient(api2, clk, "")
	got2, err := c2.SearchByTags(context.Background(), []string{"a", "b"}, "or", 20, 1)
	if err != nil {
		t.Fatalf("SearchByTags OR: %v", err)
	}
	if len(got2) != 1 || len(api2.searchCalls) != 1 || api2.searchCalls[0].Word != "a OR b" {
		t.Fatalf("OR syntax/maxItems failed: got=%v calls=%+v", got2, api2.searchCalls)
	}
}

func TestUserIllustsPagination(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	api := &fakeAPI{}
	api.userFn = func(ctx context.Context, p pixivgo.UserIllustsParams) (*pixivgo.UserIllustrations, error) {
		if len(api.userCalls) == 1 {
			return &pixivgo.UserIllustrations{
				Illusts: []pixivgo.IllustrationInfo{{ID: 1, ImageUrls: pixivgo.ImageUrls{Large: "l"}}},
				NextURL: strPtr("https://app-api.pixiv.net/v1/user/illusts?user_id=77&offset=30"),
			}, nil
		}
		return &pixivgo.UserIllustrations{
			Illusts: []pixivgo.IllustrationInfo{{ID: 2, ImageUrls: pixivgo.ImageUrls{Large: "l"}}},
		}, nil
	}
	c := testClient(api, clk, "")
	got, err := c.UserIllusts(context.Background(), 77, 20, 500)
	if err != nil {
		t.Fatalf("UserIllusts: %v", err)
	}
	if len(got) != 2 || len(api.userCalls) != 2 {
		t.Fatalf("got=%v calls=%d", got, len(api.userCalls))
	}
	p0 := api.userCalls[0]
	if p0.UserID != 77 || p0.Type != pixivgo.IllustTypeIllust || p0.Filter != pixivgo.FilterForIOS || p0.Offset != nil {
		t.Fatalf("unexpected user params: %+v", p0)
	}
	if api.userCalls[1].Offset == nil || *api.userCalls[1].Offset != 30 {
		t.Fatalf("unexpected second offset: %v", api.userCalls[1].Offset)
	}
}

func TestRateLimitRetryAndStop(t *testing.T) {
	t0 := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	// valid Retry-After -> cooldown + one retry succeeds
	clk := &fakeClock{now: t0}
	api := &fakeAPI{}
	api.searchFn = func(ctx context.Context, p pixivgo.SearchIllustParams) (*pixivgo.SearchIllustrations, error) {
		if len(api.searchCalls) == 1 {
			return nil, &pixivgo.PixivError{StatusCode: 429, Message: "slow down", Header: http.Header{"Retry-After": []string{"2"}}}
		}
		return &pixivgo.SearchIllustrations{Illusts: []pixivgo.IllustrationInfo{{ID: 1, ImageUrls: pixivgo.ImageUrls{Large: "l"}}}}, nil
	}
	c := testClient(api, clk, "")
	got, err := c.SearchByTags(context.Background(), []string{"a"}, "and", 5, 10)
	if err != nil || len(got) != 1 || len(api.searchCalls) != 3 {
		t.Fatalf("Retry-After retry failed: got=%v err=%v calls=%d", got, err, len(api.searchCalls))
	}
	foundCooldown := false
	for _, d := range clk.sleeps {
		if d == 2*time.Second {
			foundCooldown = true
		}
	}
	if !foundCooldown {
		t.Fatalf("expected 2s cooldown sleep, got %v", clk.sleeps)
	}

	// second 429 -> ErrRateLimited, exactly 2 calls
	clk2 := &fakeClock{now: t0}
	api2 := &fakeAPI{}
	api2.searchFn = func(ctx context.Context, p pixivgo.SearchIllustParams) (*pixivgo.SearchIllustrations, error) {
		return nil, &pixivgo.PixivError{StatusCode: 429, Header: http.Header{"Retry-After": []string{"2"}}}
	}
	c2 := testClient(api2, clk2, "")
	_, err = c2.SearchByTags(context.Background(), []string{"a"}, "and", 5, 10)
	if !errors.Is(err, ErrRateLimited) || len(api2.searchCalls) != 2 {
		t.Fatalf("second 429 should return ErrRateLimited after 2 calls: err=%v calls=%d", err, len(api2.searchCalls))
	}

	// missing/invalid Retry-After -> no retry
	for _, header := range []http.Header{nil, {}, {"Retry-After": []string{"nonsense"}}, {"Retry-After": []string{"-1"}}} {
		clk3 := &fakeClock{now: t0}
		api3 := &fakeAPI{}
		api3.searchFn = func(ctx context.Context, p pixivgo.SearchIllustParams) (*pixivgo.SearchIllustrations, error) {
			return nil, &pixivgo.PixivError{StatusCode: 429, Header: header}
		}
		c3 := testClient(api3, clk3, "")
		_, err = c3.SearchByTags(context.Background(), []string{"a"}, "and", 5, 10)
		if !errors.Is(err, ErrRateLimited) || len(api3.searchCalls) != 1 {
			t.Fatalf("invalid Retry-After %v: err=%v calls=%d", header, err, len(api3.searchCalls))
		}
	}
}

func TestRateLimitLongRetryAfterExceedsDeadline(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)}
	api := &fakeAPI{}
	api.searchFn = func(ctx context.Context, p pixivgo.SearchIllustParams) (*pixivgo.SearchIllustrations, error) {
		return nil, &pixivgo.PixivError{StatusCode: 429, Header: http.Header{"Retry-After": []string{"3600"}}}
	}
	c := testClient(api, clk, "")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.SearchByTags(ctx, []string{"a"}, "and", 5, 10)
	if !errors.Is(err, ErrRateLimited) || len(api.searchCalls) != 1 {
		t.Fatalf("long Retry-After should fail fast with ErrRateLimited: err=%v calls=%d", err, len(api.searchCalls))
	}
}

func TestUnauthorizedRefreshesTokenAndPersists(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)}
	tokenFile := filepath.Join(t.TempDir(), "data", "pixiv_token.json")
	api := &fakeAPI{}
	api.authFn = func(ctx context.Context, rt string) (*pixivgo.AuthResponse, error) {
		if rt != "rt" {
			t.Fatalf("auth refresh token=%q want rt", rt)
		}
		return &pixivgo.AuthResponse{AccessToken: "new-access", RefreshToken: "new-refresh", ExpiresIn: 3600}, nil
	}
	api.searchFn = func(ctx context.Context, p pixivgo.SearchIllustParams) (*pixivgo.SearchIllustrations, error) {
		if len(api.searchCalls) == 1 {
			if c := api.setAuths[len(api.setAuths)-1]; c[0] != "initial-access" {
				t.Fatalf("first call should use initial token, got %v", c)
			}
			return nil, &pixivgo.PixivError{StatusCode: 401}
		}
		if c := api.setAuths[len(api.setAuths)-1]; c[0] != "new-access" || c[1] != "new-refresh" {
			t.Fatalf("retry should use refreshed token, got %v", c)
		}
		return &pixivgo.SearchIllustrations{Illusts: []pixivgo.IllustrationInfo{{ID: 1, ImageUrls: pixivgo.ImageUrls{Large: "l"}}}}, nil
	}
	t0 := clk.now
	c := testClient(api, clk, tokenFile)
	got, err := c.SearchByTags(context.Background(), []string{"a"}, "and", 5, 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("401 refresh retry failed: got=%v err=%v", got, err)
	}
	if api.authCalls != 1 || len(api.searchCalls) != 3 {
		t.Fatalf("authCalls=%d searchCalls=%d", api.authCalls, len(api.searchCalls))
	}
	data, err := os.ReadFile(tokenFile)
	if err != nil {
		t.Fatalf("token file not persisted: %v", err)
	}
	var ts tokenStore
	if err := json.Unmarshal(data, &ts); err != nil {
		t.Fatalf("parse token file: %v", err)
	}
	if ts.AccessToken != "new-access" || ts.RefreshToken != "new-refresh" || !ts.ExpiresAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("unexpected token store: %+v", ts)
	}
}

func TestTokenLoadAndRefreshTokenMismatch(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "pixiv_token.json")
	now := time.Now()
	ts := tokenStore{AccessToken: "stored-access", RefreshToken: "stored-refresh", ExpiresAt: now.Add(time.Hour)}
	data, _ := json.Marshal(ts)
	if err := os.WriteFile(tokenFile, data, 0o644); err != nil {
		t.Fatal(err)
	}

	c, err := NewClient("", tokenFile)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if c.accessToken != "stored-access" || c.refreshToken != "stored-refresh" {
		t.Fatalf("stored token not loaded: access=%q refresh=%q", c.accessToken, c.refreshToken)
	}

	c2, err := NewClient("different-refresh", tokenFile)
	if err != nil {
		t.Fatalf("NewClient env override: %v", err)
	}
	if c2.accessToken != "" || c2.refreshToken != "different-refresh" {
		t.Fatalf("mismatched env token should discard stored access: access=%q refresh=%q", c2.accessToken, c2.refreshToken)
	}

	if _, err := NewClient("rt", filepath.Join(dir, "bad.json")); err != nil {
		// missing file is fine
		t.Fatalf("missing token file should not error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewClient("rt", filepath.Join(dir, "bad.json")); err == nil {
		t.Fatal("corrupt token file should error")
	}
}

func TestMissingRefreshToken(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	c := &Client{
		api:       &fakeAPI{},
		interval:  DefaultInterval,
		now:       clk.Now,
		sleep:     clk.Sleep,
		expiresAt: clk.now.Add(-time.Hour),
	}
	_, err := c.SearchByTags(context.Background(), []string{"a"}, "and", 1, 1)
	if !errors.Is(err, ErrMissingToken) {
		t.Fatalf("err=%v want ErrMissingToken", err)
	}
}

func TestGetArtworkUsesIllustDetail(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)}
	api := &fakeAPI{detailFn: func(ctx context.Context, p pixivgo.IllustDetailParams) (*pixivgo.IllustDetailResponse, error) {
		if p.IllustID != 151779024 {
			t.Fatalf("IllustID=%d", p.IllustID)
		}
		return &pixivgo.IllustDetailResponse{Illust: pixivgo.IllustrationInfo{
			ID:             151779024,
			Title:          "title",
			User:           pixivgo.UserInfo{ID: 9, Name: "author"},
			ImageUrls:      pixivgo.ImageUrls{Original: strPtr("orig"), Large: "large"},
			MetaSinglePage: pixivgo.MetaSinglePage{OriginalImageURL: strPtr("orig")},
		}}, nil
	}}
	c := testClient(api, clk, "")
	a, err := c.GetArtwork(context.Background(), 151779024)
	if err != nil {
		t.Fatalf("GetArtwork: %v", err)
	}
	if a.ID != 151779024 || len(a.Pages) != 1 || a.Pages[0].OriginalURL != "orig" {
		t.Fatalf("artwork=%+v", a)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	mk := func(h http.Header) error {
		return &pixivgo.PixivError{StatusCode: 429, Header: h}
	}
	if d, ok := parseRetryAfter(mk(http.Header{"Retry-After": []string{"3"}}), now); !ok || d != 3*time.Second {
		t.Fatalf("seconds: d=%v ok=%v", d, ok)
	}
	date := now.Add(5 * time.Second).Format(http.TimeFormat)
	if d, ok := parseRetryAfter(mk(http.Header{"Retry-After": []string{date}}), now); !ok || d != 5*time.Second {
		t.Fatalf("http date: d=%v ok=%v", d, ok)
	}
	if _, ok := parseRetryAfter(mk(nil), now); ok {
		t.Fatal("missing header should be invalid")
	}
	if _, ok := parseRetryAfter(errors.New("plain"), now); ok {
		t.Fatal("non-PixivError should be invalid")
	}
}
