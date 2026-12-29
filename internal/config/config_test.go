package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pixiv-tagbot/internal/filter"
)

func TestParsePresetsDefaultsAndResolution(t *testing.T) {
	raw := `{
	  "presets": {
	    "风景": {"tags": ["風景", " 風景 ", " "]},
	    "定时": {
	      "authors": [123, 456, 123], "tags": ["星空"],
	      "num": 2, "match": "or", "weight": "views", "min_bookmarks": 1000,
	      "max_pages": 5, "max_items": 120, "nsfw": "r18", "exclude_ai": false,
	      "send": "document", "dedupe_days": 0, "exclude_tags": ["漫画"],
	      "schedule": "1h", "target_chat_id": -100123, "caption": "<b>{title}</b>"
	    }
	  }
	}`
	cfg, err := ParsePresets([]byte(raw))
	if err != nil {
		t.Fatalf("ParsePresets: %v", err)
	}
	if cfg.Timezone != DefaultTimezone || cfg.Location().String() != DefaultTimezone {
		t.Fatalf("timezone=%q loc=%v", cfg.Timezone, cfg.Location())
	}

	p, ok := cfg.ResolvePreset("风景")
	if !ok {
		t.Fatal("preset 风景 missing")
	}
	if p.Num != 1 || p.Match != "and" || p.Weight != "bookmarks" || p.MinBookmarks != 500 ||
		p.MaxPages != 5 || p.MaxItems != 500 || p.NSFW != "off" || !p.ExcludeAI ||
		p.Send != "photo" || p.DedupeDays != 30 {
		t.Fatalf("defaults not applied: %+v", p)
	}
	if len(p.Tags) != 1 || p.Tags[0] != "風景" {
		t.Fatalf("tags should be trimmed/deduped: %v", p.Tags)
	}
	if p.Caption == "" || !strings.Contains(p.Caption, "{title}") {
		t.Fatalf("global caption not applied: %q", p.Caption)
	}

	p2, _ := cfg.ResolvePreset("定时")
	if p2.Num != 2 || p2.Match != "or" || p2.Weight != "views" || p2.MinBookmarks != 1000 ||
		p2.MaxPages != 5 || p2.MaxItems != 120 || p2.NSFW != "r18" || p2.ExcludeAI ||
		p2.Send != "document" || p2.DedupeDays != 0 || p2.Schedule != "1h" ||
		p2.TargetChatID != -100123 || p2.Caption != "<b>{title}</b>" {
		t.Fatalf("preset overrides not applied: %+v", p2)
	}
	if len(p2.Authors) != 2 || len(p2.ExcludeTags) != 1 {
		t.Fatalf("authors/exclude tags normalization failed: %+v", p2)
	}

	if cfg.MaleFilterValue().ExactMarkers == nil || len(cfg.MaleFilterValue().TextMarkers) == 0 {
		t.Fatal("default male filter should be populated")
	}
	mf := cfg.MaleFilterValue()
	def := filter.DefaultMaleFilter()
	if len(mf.ExactMarkers) != len(def.ExactMarkers) || len(mf.TextMarkers) != len(def.TextMarkers) {
		t.Fatalf("default male filter mismatch: %+v", mf)
	}
}

func TestParsePresetsValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"invalid json", "{", "parse presets JSON"},
		{"empty query", `{"presets":{"x":{"tags":[]}}}`, "tags or authors"},
		{"bad match", `{"presets":{"x":{"tags":["a"],"match":"xor"}}}`, "match"},
		{"bad weight", `{"presets":{"x":{"tags":["a"],"weight":"likes"}}}`, "weight"},
		{"bad nsfw", `{"presets":{"x":{"tags":["a"],"nsfw":"all_nsfw"}}}`, "nsfw"},
		{"bad send", `{"presets":{"x":{"tags":["a"],"send":"media"}}}`, "send"},
		{"bad num", `{"presets":{"x":{"tags":["a"],"num":0}}}`, "num"},
		{"bad pages", `{"presets":{"x":{"tags":["a"],"max_pages":0}}}`, "max_pages"},
		{"bad items", `{"presets":{"x":{"tags":["a"],"max_items":0}}}`, "max_items"},
		{"negative bookmarks", `{"presets":{"x":{"tags":["a"],"min_bookmarks":-1}}}`, "min_bookmarks"},
		{"negative dedupe", `{"presets":{"x":{"tags":["a"],"dedupe_days":-1}}}`, "dedupe_days"},
		{"bad author", `{"presets":{"x":{"authors":[-5]}}}`, "authors"},
		{"bad schedule", `{"presets":{"x":{"tags":["a"],"schedule":"not cron"}}}`, "schedule"},
		{"bad timezone", `{"timezone":"Mars/Base","presets":{}}`, "timezone"},
		{"space in name", `{"presets":{"bad name":{"tags":["a"]}}}`, "preset name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParsePresets([]byte(tc.raw))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want contains %q", err, tc.want)
			}
		})
	}
}

func TestLoadPresetsMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "missing.json")
	cfg, err := LoadPresets(path)
	if err != nil {
		t.Fatalf("LoadPresets: %v", err)
	}
	if len(cfg.PresetList()) != 0 {
		t.Fatalf("expected no presets, got %d", len(cfg.PresetList()))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("presets file not created: %v", err)
	}
	if _, err := ParsePresets(raw); err != nil {
		t.Fatalf("generated presets invalid: %v", err)
	}
}

func TestLoadEnv(t *testing.T) {
	dir := t.TempDir()
	oldWD, _ := os.Getwd()
	defer os.Chdir(oldWD)
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TAGBOT_TOKEN", "env-token")
	t.Setenv("ADMIN_ID", "42")
	t.Setenv("PIXIV_REFRESH_TOKEN", "rt")
	t.Setenv("TAGBOT_DATA_DIR", "")
	t.Setenv("TAGBOT_PRESETS_FILE", "legacy.json")
	t.Setenv("TAGBOT_API_URL", "https://api.example.com/")
	env, err := LoadEnv()
	if err != nil {
		t.Fatalf("LoadEnv: %v", err)
	}
	if env.BotToken != "env-token" || env.AdminID != 42 || env.PixivRefreshToken != "rt" ||
		env.DataDir != "data" ||
		env.PixivTokenFile != filepath.Join("data", "pixiv_token.json") ||
		env.PresetsFile != filepath.Join("data", "tagbot_presets.json") ||
		env.HistoryFile != filepath.Join("data", "tagbot_history.json") ||
		env.SettingsFile != filepath.Join("data", "tagbot_settings.json") ||
		env.LastQueryFile != filepath.Join("data", "tagbot_last_query.json") ||
		env.TagDictFile != filepath.Join("data", "tag_zh.json") ||
		env.TagLearnFile != filepath.Join("data", "tag_learn.json") ||
		env.APIURL != "https://api.example.com" {
		t.Fatalf("unexpected env: %+v", env)
	}

	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("TAGBOT_TOKEN=file-token\nADMIN_ID=7\nTAGBOT_DATA_DIR=custom-data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env, err = LoadEnv()
	if err != nil {
		t.Fatalf("LoadEnv with .env: %v", err)
	}
	if env.BotToken != "file-token" || env.AdminID != 7 || env.DataDir != "custom-data" ||
		env.PresetsFile != filepath.Join("custom-data", "tagbot_presets.json") ||
		env.PixivTokenFile != filepath.Join("custom-data", "pixiv_token.json") {
		t.Fatalf(".env should take precedence: %+v", env)
	}
}

func TestLoadEnvErrors(t *testing.T) {
	dir := t.TempDir()
	oldWD, _ := os.Getwd()
	defer os.Chdir(oldWD)
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TAGBOT_TOKEN", "")
	if _, err := LoadEnv(); err == nil || !strings.Contains(err.Error(), "TAGBOT_TOKEN") {
		t.Fatalf("expected TAGBOT_TOKEN error, got %v", err)
	}
	t.Setenv("TAGBOT_TOKEN", "tok")
	t.Setenv("ADMIN_ID", "abc")
	if _, err := LoadEnv(); err == nil || !strings.Contains(err.Error(), "ADMIN_ID") {
		t.Fatalf("expected ADMIN_ID error, got %v", err)
	}
}
