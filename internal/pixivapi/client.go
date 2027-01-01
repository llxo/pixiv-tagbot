package pixivapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/txperl/pixivgo"
	"golang.org/x/time/rate"

	"pixiv-tagbot/internal/model"
)

// DefaultInterval is the minimum gap between Pixiv API requests.
const DefaultInterval = 200 * time.Millisecond

var (
	// ErrRateLimited is returned when Pixiv keeps returning HTTP 429 or sends
	// no valid Retry-After header.
	ErrRateLimited = errors.New("pixiv rate limited")
	// ErrMissingToken is returned when no refresh token is available.
	ErrMissingToken = errors.New("pixiv refresh token is not configured")
)

type pixivClient interface {
	Auth(ctx context.Context, refreshToken string) (*pixivgo.AuthResponse, error)
	SearchIllust(ctx context.Context, params pixivgo.SearchIllustParams) (*pixivgo.SearchIllustrations, error)
	UserIllusts(ctx context.Context, params pixivgo.UserIllustsParams) (*pixivgo.UserIllustrations, error)
	IllustDetail(ctx context.Context, params pixivgo.IllustDetailParams) (*pixivgo.IllustDetailResponse, error)
	SetAuth(accessToken string, refreshToken string)
}

type tokenStore struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// Client wraps pixivgo with token persistence/refresh, request pacing and
// 429 Retry-After handling. It implements the bot's artwork source interface.
type Client struct {
	api       pixivClient
	tokenFile string

	tokenMu      sync.Mutex
	refreshToken string
	accessToken  string
	expiresAt    time.Time

	paceMu        sync.Mutex
	limiter       *rate.Limiter
	cooldownUntil time.Time
	interval      time.Duration
	now           func() time.Time
	sleep         func(context.Context, time.Duration) error
}

// Option customizes a Client.
type Option func(*Client)

// WithInterval changes the minimum request interval.
func WithInterval(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 {
			c.interval = d
		}
	}
}

// NewClient creates a Pixiv client. If tokenFile exists and matches the
// configured refresh token, its access token is reused until expiry.
func NewClient(refreshToken, tokenFile string) (*Client, error) {
	c := &Client{
		api: pixivgo.NewClient(
			pixivgo.WithHTTPClient(&http.Client{
				Timeout: 15 * time.Second,
			}),
			pixivgo.WithAcceptLanguage("zh-cn"),
		),
		tokenFile:    strings.TrimSpace(tokenFile),
		refreshToken: strings.TrimSpace(refreshToken),
		interval:     DefaultInterval,
		now:          time.Now,
		sleep:        sleepCtx,
	}
	if c.tokenFile != "" {
		if err := c.loadTokenLocked(); err != nil {
			return nil, err
		}
	}
	c.api.SetAuth(c.accessToken, c.refreshToken)
	return c, nil
}

func (c *Client) loadTokenLocked() error {
	data, err := os.ReadFile(c.tokenFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read Pixiv token file: %w", err)
	}
	if len(data) == 0 {
		return nil
	}
	var ts tokenStore
	if err := json.Unmarshal(data, &ts); err != nil {
		return fmt.Errorf("parse Pixiv token file: %w", err)
	}
	if c.refreshToken != "" && ts.RefreshToken != "" && c.refreshToken != ts.RefreshToken {
		// Environment token changed; ignore the old access token.
		return nil
	}
	if c.refreshToken == "" {
		c.refreshToken = ts.RefreshToken
	}
	c.accessToken = ts.AccessToken
	c.expiresAt = ts.ExpiresAt
	return nil
}

func (c *Client) persistTokenLocked() error {
	if c.tokenFile == "" {
		return nil
	}
	dir := filepath.Dir(c.tokenFile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create Pixiv token directory: %w", err)
	}
	data, err := json.MarshalIndent(tokenStore{
		AccessToken:  c.accessToken,
		RefreshToken: c.refreshToken,
		ExpiresAt:    c.expiresAt,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal Pixiv token: %w", err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".pixiv-token-*.tmp")
	if err != nil {
		return fmt.Errorf("create Pixiv token temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("write Pixiv token temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close Pixiv token temp file: %w", err)
	}
	if err := os.Rename(tmpName, c.tokenFile); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("replace Pixiv token file: %w", err)
	}
	return nil
}

// ensureAuth refreshes the access token when it is missing or expiring soon.
func (c *Client) ensureAuth(ctx context.Context, force bool) error {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if !force && c.accessToken != "" && c.now().Add(time.Minute).Before(c.expiresAt) {
		return nil
	}
	if c.refreshToken == "" {
		return ErrMissingToken
	}
	resp, err := c.api.Auth(ctx, c.refreshToken)
	if err != nil {
		return fmt.Errorf("Pixiv authentication failed: %w", err)
	}
	if strings.TrimSpace(resp.AccessToken) == "" {
		return errors.New("Pixiv auth response missing access_token")
	}
	c.accessToken = resp.AccessToken
	if rt := strings.TrimSpace(resp.RefreshToken); rt != "" {
		c.refreshToken = rt
	}
	ttl := time.Duration(resp.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = time.Hour
	}
	c.expiresAt = c.now().Add(ttl)
	c.api.SetAuth(c.accessToken, c.refreshToken)
	if err := c.persistTokenLocked(); err != nil {
		return err
	}
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// acquire enforces shared pacing and any active 429 cooldown.
func (c *Client) acquire(ctx context.Context) error {
	c.paceMu.Lock()
	defer c.paceMu.Unlock()
	if c.limiter == nil {
		interval := c.interval
		if interval <= 0 {
			interval = DefaultInterval
		}
		c.limiter = rate.NewLimiter(rate.Every(interval), 1)
	}
	now := c.now()
	reservation := c.limiter.ReserveN(now, 1)
	if !reservation.OK() {
		return errors.New("rate limiter cannot reserve request")
	}
	wait := reservation.DelayFrom(now)
	if wait < 0 {
		wait = 0
	}
	if c.cooldownUntil.After(now.Add(wait)) {
		reservation.CancelAt(now)
		reservation = nil
		wait = c.cooldownUntil.Sub(now)
	}
	if wait > 0 {
		if err := c.sleep(ctx, wait); err != nil {
			if reservation != nil {
				reservation.CancelAt(now)
			}
			return err
		}
	}
	return nil
}

func (c *Client) setCooldown(d time.Duration) {
	c.paceMu.Lock()
	until := c.now().Add(d)
	if until.After(c.cooldownUntil) {
		c.cooldownUntil = until
	}
	c.paceMu.Unlock()
}

func isStatus(err error, code int) bool {
	var pe *pixivgo.PixivError
	return errors.As(err, &pe) && pe.StatusCode == code
}

func parseRetryAfter(err error, now time.Time) (time.Duration, bool) {
	var pe *pixivgo.PixivError
	if !errors.As(err, &pe) || pe.Header == nil {
		return 0, false
	}
	raw := strings.TrimSpace(pe.Header.Get("Retry-After"))
	if raw == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs < 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(raw); err == nil {
		d := t.Sub(now)
		if d < 0 {
			d = 0
		}
		return d, true
	}
	return 0, false
}

func (c *Client) callOnce(ctx context.Context, fn func() error) error {
	if err := c.acquire(ctx); err != nil {
		return err
	}
	return fn()
}

// doRead executes a safe read: refresh token if needed, respect pacing, retry
// once on 401 after refreshing, and retry once on 429 with a valid Retry-After.
func (c *Client) doRead(ctx context.Context, fn func() error) error {
	if err := c.ensureAuth(ctx, false); err != nil {
		return err
	}
	err := c.callOnce(ctx, fn)
	if err == nil {
		return nil
	}
	if isStatus(err, http.StatusUnauthorized) {
		if rerr := c.ensureAuth(ctx, true); rerr != nil {
			return rerr
		}
		return c.callOnce(ctx, fn)
	}
	if isStatus(err, http.StatusTooManyRequests) {
		wait, ok := parseRetryAfter(err, c.now())
		if !ok {
			return fmt.Errorf("%w: %v", ErrRateLimited, err)
		}
		c.setCooldown(wait)
		if deadline, has := ctx.Deadline(); has && time.Until(deadline) < wait {
			return fmt.Errorf("%w: Retry-After %s exceeds remaining budget", ErrRateLimited, wait)
		}
		if rerr := c.callOnce(ctx, fn); rerr != nil {
			if isStatus(rerr, http.StatusTooManyRequests) {
				return fmt.Errorf("%w: %v", ErrRateLimited, rerr)
			}
			return rerr
		}
		return nil
	}
	return err
}

func nextOffset(nextURL *string, prev int) (int, bool) {
	if nextURL == nil || strings.TrimSpace(*nextURL) == "" {
		return 0, false
	}
	vals := pixivgo.ParseNextURL(nextURL)
	if vals == nil {
		return 0, false
	}
	raw := strings.TrimSpace(vals.Get("offset"))
	if raw == "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= prev {
		return 0, false
	}
	return n, true
}

// SearchByTags searches with exact tag matching. match "or" joins tags with
// " OR ", otherwise with a space (AND). Pages are followed serially via
// next_url up to maxPages / maxItems. If exact tag results run out before
// maxItems, a keyword search fills the remainder with works that mention the
// query in title/caption/tags (for tags rarely used as actual tags).
func (c *Client) SearchByTags(ctx context.Context, tags []string, match string, maxPages, maxItems int) ([]model.Artwork, error) {
	if len(tags) == 0 {
		return nil, errors.New("search tags must not be empty")
	}
	if maxPages < 1 {
		maxPages = 1
	}
	if maxItems < 1 {
		maxItems = 1
	}
	sep := " "
	if strings.EqualFold(match, "or") {
		sep = " OR "
	}
	word := strings.Join(tags, sep)
	params := pixivgo.SearchIllustParams{
		Word:   word,
		Sort:   pixivgo.SortDateDesc,
		Filter: pixivgo.FilterForIOS,
	}
	var out []model.Artwork
	seen := make(map[int]struct{})
	pagesUsed := 0
	// run searches one target serially; it reports whether the result set was
	// exhausted (no next page) rather than stopped by page/item limits.
	run := func(target pixivgo.SearchTarget, pageBudget int) (bool, error) {
		offset := 0
		for page := 0; page < pageBudget && len(out) < maxItems; page++ {
			pagesUsed++
			p := params
			p.SearchTarget = target
			if page > 0 {
				p.Offset = &offset
			}
			var resp *pixivgo.SearchIllustrations
			err := c.doRead(ctx, func() error {
				var err error
				resp, err = c.api.SearchIllust(ctx, p)
				return err
			})
			if err != nil {
				return false, fmt.Errorf("Pixiv search failed: %w", err)
			}
			if resp == nil || len(resp.Illusts) == 0 {
				return true, nil
			}
			for _, info := range resp.Illusts {
				if len(out) >= maxItems {
					break
				}
				if target == pixivgo.Keyword && !searchTermsMatch(info, tags, match) {
					continue
				}
				a, ok := convertIllustration(info)
				if !ok {
					continue
				}
				if _, dup := seen[a.ID]; dup {
					continue
				}
				if target == pixivgo.Keyword {
					a.KeywordMatched = true
				}
				seen[a.ID] = struct{}{}
				out = append(out, a)
			}
			if len(out) >= maxItems {
				return false, nil
			}
			next, ok := nextOffset(resp.NextURL, offset)
			if !ok {
				return true, nil
			}
			offset = next
		}
		return false, nil
	}

	exhausted, err := run(pixivgo.ExactMatchForTags, maxPages)
	if err != nil {
		return nil, err
	}
	if exhausted && len(out) < maxItems && pagesUsed < maxPages {
		// Best-effort supplement: keep exact results if keyword search fails.
		_, _ = run(pixivgo.Keyword, maxPages-pagesUsed)
	}
	return out, nil
}

// searchTermsMatch reports whether keyword-search result text mentions the
// query terms. Tags match exactly; title/caption match by case-insensitive
// substring. Empty terms are ignored.
func searchTermsMatch(info pixivgo.IllustrationInfo, tags []string, match string) bool {
	terms := make([]string, 0, len(tags))
	for _, t := range tags {
		if term := strings.ToLower(strings.TrimSpace(t)); term != "" {
			terms = append(terms, term)
		}
	}
	if len(terms) == 0 {
		return true
	}
	title := strings.ToLower(info.Title)
	caption := strings.ToLower(info.Caption)
	tagSet := make(map[string]struct{}, len(info.Tags)*2)
	for _, t := range info.Tags {
		if name := strings.ToLower(strings.TrimSpace(t.Name)); name != "" {
			tagSet[name] = struct{}{}
		}
		if t.TranslatedName != nil {
			if name := strings.ToLower(strings.TrimSpace(*t.TranslatedName)); name != "" {
				tagSet[name] = struct{}{}
			}
		}
	}
	termMatches := func(term string) bool {
		if _, ok := tagSet[term]; ok {
			return true
		}
		return strings.Contains(title, term) || strings.Contains(caption, term)
	}
	if strings.EqualFold(match, "or") {
		for _, term := range terms {
			if termMatches(term) {
				return true
			}
		}
		return false
	}
	for _, term := range terms {
		if !termMatches(term) {
			return false
		}
	}
	return true
}

// UserIllusts fetches an author's illustrations serially via next_url.
func (c *Client) UserIllusts(ctx context.Context, authorID int, maxPages, maxItems int) ([]model.Artwork, error) {
	if authorID <= 0 {
		return nil, errors.New("invalid author ID")
	}
	if maxPages < 1 {
		maxPages = 1
	}
	if maxItems < 1 {
		maxItems = 1
	}
	params := pixivgo.UserIllustsParams{
		UserID: authorID,
		Type:   pixivgo.IllustTypeIllust,
		Filter: pixivgo.FilterForIOS,
	}
	var out []model.Artwork
	offset := 0
	for page := 0; page < maxPages && len(out) < maxItems; page++ {
		p := params
		if page > 0 {
			p.Offset = &offset
		}
		var resp *pixivgo.UserIllustrations
		err := c.doRead(ctx, func() error {
			var err error
			resp, err = c.api.UserIllusts(ctx, p)
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("fetch author %d artworks failed: %w", authorID, err)
		}
		if resp == nil || len(resp.Illusts) == 0 {
			break
		}
		for _, info := range resp.Illusts {
			if len(out) >= maxItems {
				break
			}
			if a, ok := convertIllustration(info); ok {
				out = append(out, a)
			}
		}
		if len(out) >= maxItems {
			break
		}
		next, ok := nextOffset(resp.NextURL, offset)
		if !ok {
			break
		}
		offset = next
	}
	return out, nil
}

// GetArtwork fetches one illustration by ID.
func (c *Client) GetArtwork(ctx context.Context, id int) (model.Artwork, error) {
	if id <= 0 {
		return model.Artwork{}, errors.New("invalid artwork ID")
	}
	var resp *pixivgo.IllustDetailResponse
	err := c.doRead(ctx, func() error {
		var err error
		resp, err = c.api.IllustDetail(ctx, pixivgo.IllustDetailParams{IllustID: id})
		return err
	})
	if err != nil {
		return model.Artwork{}, fmt.Errorf("Pixiv fetch artwork %d failed: %w", id, err)
	}
	if resp == nil {
		return model.Artwork{}, fmt.Errorf("Pixiv artwork %d not found", id)
	}
	a, ok := convertIllustration(resp.Illust)
	if !ok {
		return model.Artwork{}, fmt.Errorf("Pixiv artwork %d has no usable images", id)
	}
	return a, nil
}

func parsePublishedAt(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return time.Time{}
}

func derefPtr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func convertIllustration(info pixivgo.IllustrationInfo) (model.Artwork, bool) {
	id := info.ID.Int()
	if id <= 0 {
		return model.Artwork{}, false
	}
	a := model.Artwork{
		ID:            id,
		Type:          info.Type,
		Title:         info.Title,
		Author:        info.User.Name,
		AuthorID:      info.User.ID.Int(),
		URL:           fmt.Sprintf("https://www.pixiv.net/artworks/%d", id),
		XRestrict:     info.XRestrict,
		AIType:        info.IllustAIType,
		BookmarkCount: info.TotalBookmarks,
		ViewCount:     info.TotalView,
		PublishedAt:   parsePublishedAt(info.CreateDate),
	}
	for _, t := range info.Tags {
		a.Tags = append(a.Tags, model.Tag{
			Name:           t.Name,
			TranslatedName: derefPtr(t.TranslatedName),
		})
	}

	if len(info.MetaPages) > 0 {
		for _, mp := range info.MetaPages {
			original := derefPtr(mp.ImageUrls.Original)
			photo := firstNonEmpty(mp.ImageUrls.Large, mp.ImageUrls.Medium, mp.ImageUrls.SquareMedium, original)
			if photo == "" && original == "" {
				continue
			}
			a.Pages = append(a.Pages, model.Page{PhotoURL: photo, OriginalURL: original})
		}
	} else {
		original := firstNonEmpty(derefPtr(info.MetaSinglePage.OriginalImageURL), derefPtr(info.ImageUrls.Original))
		photo := firstNonEmpty(info.ImageUrls.Large, info.ImageUrls.Medium, info.ImageUrls.SquareMedium, original)
		if photo != "" || original != "" {
			a.Pages = append(a.Pages, model.Page{PhotoURL: photo, OriginalURL: original})
		}
	}
	if len(a.Pages) == 0 {
		return model.Artwork{}, false
	}
	return a, true
}
