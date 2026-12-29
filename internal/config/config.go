package config

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"pixiv-tagbot/internal/caption"
	"pixiv-tagbot/internal/filter"
)

const (
	DefaultTimezone     = "Asia/Shanghai"
	DefaultNum          = 1
	DefaultMatch        = filter.MatchAnd
	DefaultWeight       = "bookmarks"
	DefaultMinBookmarks = 500
	DefaultMaxPages     = 5
	DefaultMaxItems     = 500
	DefaultNSFW         = filter.NSFWOff
	DefaultExcludeAI    = true
	DefaultSend         = "photo"
	DefaultDedupeDays   = 30
)

// MaleFilterConfig allows overriding the built-in male hard-filter markers.
type MaleFilterConfig struct {
	TextMarkers  []string `json:"text_markers"`
	ExactMarkers []string `json:"exact_markers"`
}

// Defaults holds default values applied to every preset unless overridden.
type Defaults struct {
	Num          int    `json:"num"`
	Match        string `json:"match"`
	Weight       string `json:"weight"`
	MinBookmarks int    `json:"min_bookmarks"`
	MaxPages     int    `json:"max_pages"`
	MaxItems     int    `json:"max_items"`
	NSFW         string `json:"nsfw"`
	ExcludeAI    bool   `json:"exclude_ai"`
	Send         string `json:"send"`
	DedupeDays   int    `json:"dedupe_days"`
}

// Preset is the raw JSON preset. Pointer fields distinguish "omitted" from
// explicit zero values so defaults apply correctly.
type Preset struct {
	Description   string   `json:"description,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Authors       []int    `json:"authors,omitempty"`
	ExcludeTags   []string `json:"exclude_tags,omitempty"`
	Num           *int     `json:"num,omitempty"`
	Match         *string  `json:"match,omitempty"`
	Weight        *string  `json:"weight,omitempty"`
	MinBookmarks  *int     `json:"min_bookmarks,omitempty"`
	MaxPages      *int     `json:"max_pages,omitempty"`
	MaxItems      *int     `json:"max_items,omitempty"`
	NSFW          *string  `json:"nsfw,omitempty"`
	ExcludeAI     *bool    `json:"exclude_ai,omitempty"`
	Send          *string  `json:"send,omitempty"`
	DedupeDays    *int     `json:"dedupe_days,omitempty"`
	Schedule      string   `json:"schedule,omitempty"`
	ScheduleStart string   `json:"schedule_start,omitempty"`
	TargetChatID  *int64   `json:"target_chat_id,omitempty"`
	Caption       *string  `json:"caption,omitempty"`
}

// ResolvedPreset is a preset with defaults applied and overrides merged.
type ResolvedPreset struct {
	Name          string
	Description   string
	Tags          []string
	Authors       []int
	ExcludeTags   []string
	ExcludeTypes  []string
	Num           int
	Match         string
	Weight        string
	MinBookmarks  int
	Limit         int
	MaxPages      int
	MaxItems      int
	NSFW          string
	ExcludeAI     bool
	Send          string
	DedupeDays    int
	Schedule      string
	ScheduleStart time.Time
	TargetChatID  int64
	Caption       string
}

// Config is a validated, immutable presets snapshot.
type Config struct {
	Timezone   string            `json:"timezone"`
	Defaults   Defaults          `json:"defaults"`
	Caption    string            `json:"caption"`
	MaleFilter MaleFilterConfig  `json:"male_filter"`
	Presets    map[string]Preset `json:"presets"`

	location *time.Location
	resolved map[string]ResolvedPreset
}

func defaultConfig() *Config {
	mf := filter.DefaultMaleFilter()
	return &Config{
		Timezone: DefaultTimezone,
		Defaults: Defaults{
			Num:          DefaultNum,
			Match:        DefaultMatch,
			Weight:       DefaultWeight,
			MinBookmarks: DefaultMinBookmarks,
			MaxPages:     DefaultMaxPages,
			MaxItems:     DefaultMaxItems,
			NSFW:         DefaultNSFW,
			ExcludeAI:    DefaultExcludeAI,
			Send:         DefaultSend,
			DedupeDays:   DefaultDedupeDays,
		},
		Caption: caption.DefaultTemplate,
		MaleFilter: MaleFilterConfig{
			TextMarkers:  append([]string(nil), mf.TextMarkers...),
			ExactMarkers: append([]string(nil), mf.ExactMarkers...),
		},
	}
}

// LoadPresets reads, applies defaults to, and validates a presets JSON file.
// A missing file is created with an empty preset list.
func LoadPresets(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read presets file: %w", err)
		}
		root := map[string]json.RawMessage{"presets": json.RawMessage("{}")}
		if werr := writePresetsRaw(path, root); werr != nil {
			return nil, fmt.Errorf("create presets file: %w", werr)
		}
		data = []byte("{\"presets\":{}}")
	}
	return ParsePresets(data)
}

// ParsePresets parses and validates preset JSON bytes.
func ParsePresets(data []byte) (*Config, error) {
	cfg := defaultConfig()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse presets JSON: %w", err)
	}
	if cfg.Presets == nil {
		cfg.Presets = make(map[string]Preset)
	}
	if strings.TrimSpace(cfg.Timezone) == "" {
		cfg.Timezone = DefaultTimezone
	}
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone %q: %w", cfg.Timezone, err)
	}
	cfg.location = loc

	base := ResolvedPreset{
		Name:         "(defaults)",
		Num:          cfg.Defaults.Num,
		Match:        cfg.Defaults.Match,
		Weight:       cfg.Defaults.Weight,
		MinBookmarks: cfg.Defaults.MinBookmarks,
		MaxPages:     cfg.Defaults.MaxPages,
		MaxItems:     cfg.Defaults.MaxItems,
		NSFW:         cfg.Defaults.NSFW,
		ExcludeAI:    cfg.Defaults.ExcludeAI,
		Send:         cfg.Defaults.Send,
		DedupeDays:   cfg.Defaults.DedupeDays,
		Caption:      cfg.Caption,
	}
	if err := validate(base, false); err != nil {
		return nil, fmt.Errorf("invalid defaults: %w", err)
	}

	cfg.resolved = make(map[string]ResolvedPreset, len(cfg.Presets))
	names := make([]string, 0, len(cfg.Presets))
	for name := range cfg.Presets {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if strings.TrimSpace(name) == "" || strings.ContainsAny(name, " \t\r\n") {
			return nil, fmt.Errorf("preset name %q must not be empty or contain whitespace", name)
		}
		r := resolve(name, cfg.Presets[name], cfg.Defaults, cfg.Caption)
		if err := ValidateResolved(r); err != nil {
			return nil, fmt.Errorf("invalid preset %q: %w", name, err)
		}
		cfg.resolved[name] = r
	}
	return cfg, nil
}

func resolve(name string, p Preset, d Defaults, globalCaption string) ResolvedPreset {
	r := ResolvedPreset{
		Name:         name,
		Description:  strings.TrimSpace(p.Description),
		Tags:         normalizeTags(p.Tags),
		Authors:      normalizeAuthors(p.Authors),
		ExcludeTags:  normalizeTags(p.ExcludeTags),
		Num:          d.Num,
		Match:        d.Match,
		Weight:       d.Weight,
		MinBookmarks: d.MinBookmarks,
		MaxPages:     d.MaxPages,
		MaxItems:     d.MaxItems,
		NSFW:         d.NSFW,
		ExcludeAI:    d.ExcludeAI,
		Send:         d.Send,
		DedupeDays:   d.DedupeDays,
		Schedule:     strings.TrimSpace(p.Schedule),
		Caption:      globalCaption,
	}
	if p.Num != nil {
		r.Num = *p.Num
	}
	if p.Match != nil {
		r.Match = strings.ToLower(strings.TrimSpace(*p.Match))
	}
	if p.Weight != nil {
		r.Weight = strings.ToLower(strings.TrimSpace(*p.Weight))
	}
	if p.MinBookmarks != nil {
		r.MinBookmarks = *p.MinBookmarks
	}
	if p.MaxPages != nil {
		r.MaxPages = *p.MaxPages
	}
	if p.MaxItems != nil {
		r.MaxItems = *p.MaxItems
	}
	if p.NSFW != nil {
		r.NSFW = strings.ToLower(strings.TrimSpace(*p.NSFW))
	}
	if p.ExcludeAI != nil {
		r.ExcludeAI = *p.ExcludeAI
	}
	if p.Send != nil {
		r.Send = strings.ToLower(strings.TrimSpace(*p.Send))
	}
	if p.DedupeDays != nil {
		r.DedupeDays = *p.DedupeDays
	}
	if p.TargetChatID != nil {
		r.TargetChatID = *p.TargetChatID
	}
	if p.Caption != nil && strings.TrimSpace(*p.Caption) != "" {
		r.Caption = *p.Caption
	}
	if raw := strings.TrimSpace(p.ScheduleStart); raw != "" {
		if start, err := time.Parse(time.RFC3339, raw); err == nil {
			r.ScheduleStart = start
		}
	}
	return r
}

func normalizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := make(map[string]struct{}, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		key := filter.NormalizeTag(t)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, t)
	}
	return out
}

func normalizeAuthors(ids []int) []int {
	out := make([]int, 0, len(ids))
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// ValidateResolved checks a preset after defaults and command overrides.
func ValidateResolved(r ResolvedPreset) error {
	return validate(r, true)
}

func validate(r ResolvedPreset, requireQuery bool) error {
	if r.Num < 1 {
		return errors.New("num must be >= 1")
	}
	if r.MaxPages < 1 {
		return errors.New("max_pages must be >= 1")
	}
	if r.MaxItems < 1 {
		return errors.New("max_items must be >= 1")
	}
	if r.MinBookmarks < 0 {
		return errors.New("min_bookmarks must be >= 0")
	}
	if r.DedupeDays < 0 {
		return errors.New("dedupe_days must be >= 0")
	}
	switch r.Match {
	case filter.MatchAnd, filter.MatchOr:
	default:
		return fmt.Errorf("match must be and or or, got %q", r.Match)
	}
	switch r.Weight {
	case "bookmarks", "views", "uniform":
	default:
		return fmt.Errorf("weight must be bookmarks, views or uniform, got %q", r.Weight)
	}
	switch r.NSFW {
	case filter.NSFWOff, filter.NSFWR18, filter.NSFWAll:
	default:
		return fmt.Errorf("nsfw must be off, r18 or all, got %q", r.NSFW)
	}
	switch r.Send {
	case "photo", "document":
	default:
		return fmt.Errorf("send must be photo or document, got %q", r.Send)
	}
	for _, id := range r.Authors {
		if id <= 0 {
			return fmt.Errorf("authors contains invalid user ID %d", id)
		}
	}
	if requireQuery && len(normalizeTags(r.Tags)) == 0 && len(normalizeAuthors(r.Authors)) == 0 {
		return errors.New("at least one of tags or authors is required")
	}
	if r.Schedule != "" {
		if _, err := ParseSchedule(r.Schedule); err != nil {
			return fmt.Errorf("invalid schedule %q: %w", r.Schedule, err)
		}
	}
	return nil
}

// Location returns the configured update timezone.
func (c *Config) Location() *time.Location {
	if c.location == nil {
		return time.UTC
	}
	return c.location
}

// ResolvePreset returns the resolved preset by name.
func (c *Config) ResolvePreset(name string) (ResolvedPreset, bool) {
	r, ok := c.resolved[name]
	return r, ok
}

// PresetList returns all resolved presets sorted by name.
func (c *Config) PresetList() []ResolvedPreset {
	out := make([]ResolvedPreset, 0, len(c.resolved))
	for _, r := range c.resolved {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// DefaultPreset returns a resolved preset populated only from defaults and the
// global caption. It is used as the base for direct /pick tag queries.
func (c *Config) DefaultPreset(name string) ResolvedPreset {
	return ResolvedPreset{
		Name:         name,
		Num:          c.Defaults.Num,
		Match:        c.Defaults.Match,
		Weight:       c.Defaults.Weight,
		MinBookmarks: c.Defaults.MinBookmarks,
		MaxPages:     c.Defaults.MaxPages,
		MaxItems:     c.Defaults.MaxItems,
		NSFW:         c.Defaults.NSFW,
		ExcludeAI:    c.Defaults.ExcludeAI,
		Send:         c.Defaults.Send,
		DedupeDays:   c.Defaults.DedupeDays,
		Caption:      c.Caption,
	}
}

// MaleFilterValue converts config markers into a filter.MaleFilter.
func (c *Config) MaleFilterValue() filter.MaleFilter {
	return filter.MaleFilter{
		TextMarkers:  append([]string(nil), c.MaleFilter.TextMarkers...),
		ExactMarkers: append([]string(nil), c.MaleFilter.ExactMarkers...),
	}
}

// Env holds process-level configuration loaded from .env / environment.
type Env struct {
	BotToken          string
	AdminID           int64
	ChannelID         int64
	CommentGroupID    int64
	PixivRefreshToken string
	DataDir           string
	PixivTokenFile    string
	PresetsFile       string
	HistoryFile       string
	SettingsFile      string
	LastQueryFile     string
	TagDictFile       string
	TagLearnFile      string
	APIURL            string
}

// LoadEnv loads .env (if present in cwd) then environment variables.
// Values in .env take precedence over process environment variables.
func LoadEnv() (Env, error) {
	dotEnv, _ := readDotEnv(".env")
	getStr := func(key string) string {
		if v, ok := dotEnv[key]; ok {
			return strings.TrimSpace(v)
		}
		return strings.TrimSpace(os.Getenv(key))
	}

	dataDir := getStr("TAGBOT_DATA_DIR")
	if dataDir == "" {
		dataDir = "data"
	}
	env := Env{
		BotToken:          getStr("TAGBOT_TOKEN"),
		PixivRefreshToken: getStr("PIXIV_REFRESH_TOKEN"),
		DataDir:           dataDir,
		PixivTokenFile:    filepath.Join(dataDir, "pixiv_token.json"),
		PresetsFile:       filepath.Join(dataDir, "tagbot_presets.json"),
		HistoryFile:       filepath.Join(dataDir, "tagbot_history.json"),
		SettingsFile:      filepath.Join(dataDir, "tagbot_settings.json"),
		LastQueryFile:     filepath.Join(dataDir, "tagbot_last_query.json"),
		TagDictFile:       filepath.Join(dataDir, "tag_zh.json"),
		TagLearnFile:      filepath.Join(dataDir, "tag_learn.json"),
		APIURL:            getStr("TAGBOT_API_URL"),
	}
	if env.BotToken == "" {
		return Env{}, errors.New("TAGBOT_TOKEN is required")
	}
	adminRaw := getStr("ADMIN_ID")
	if adminRaw == "" {
		return Env{}, errors.New("ADMIN_ID is required")
	}
	adminID, err := strconv.ParseInt(adminRaw, 10, 64)
	if err != nil || adminID <= 0 {
		return Env{}, fmt.Errorf("invalid ADMIN_ID: %q", adminRaw)
	}
	env.AdminID = adminID

	parseOptionalID := func(name, raw string) (int64, error) {
		if raw == "" {
			return 0, nil
		}
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v == 0 {
			return 0, fmt.Errorf("invalid %s: %q", name, raw)
		}
		return v, nil
	}
	if env.ChannelID, err = parseOptionalID("TAGBOT_CHANNEL_ID", getStr("TAGBOT_CHANNEL_ID")); err != nil {
		return Env{}, err
	}
	if env.CommentGroupID, err = parseOptionalID("TAGBOT_COMMENT_GROUP_ID", getStr("TAGBOT_COMMENT_GROUP_ID")); err != nil {
		return Env{}, err
	}

	if env.APIURL == "" {
		env.APIURL = "https://api.telegram.org"
	}
	env.APIURL = strings.TrimRight(env.APIURL, "/")
	return env, nil
}

func readDotEnv(path string) (map[string]string, error) {
	res := make(map[string]string)
	f, err := os.Open(path)
	if err != nil {
		return res, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		res[key] = val
	}
	return res, scanner.Err()
}
