package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultPreset(t *testing.T) {
	cfg, err := ParsePresets([]byte(`{"caption":"<b>{title}</b>","presets":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.DefaultPreset("direct")
	if p.Name != "direct" || p.Num != 1 || p.Match != "and" || p.Weight != "bookmarks" ||
		p.MinBookmarks != 500 || p.MaxPages != 5 || p.MaxItems != 500 || p.NSFW != "off" ||
		!p.ExcludeAI || p.Send != "photo" || p.DedupeDays != 30 || p.Caption != "<b>{title}</b>" {
		t.Fatalf("unexpected default preset: %+v", p)
	}
	if len(p.Tags) != 0 || len(p.Authors) != 0 || len(p.ExcludeTags) != 0 {
		t.Fatalf("default preset should have no query filters: %+v", p)
	}
}

func TestSavePresetPreservesFieldsAndReloads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data", "presets.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := `{
	  "timezone": "Asia/Tokyo",
	  "custom_top": "keep-me",
	  "presets": {
	    "旧": {"description": "desc", "tags": ["a"], "schedule": "1h", "target_chat_id": -100}
	  }
	}`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := ParsePresets([]byte(initial))
	if err != nil {
		t.Fatal(err)
	}

	r := cfg.DefaultPreset("direct")
	r.Tags = []string{"b", "c"}
	r.ExcludeTags = []string{"漫画"}
	r.Authors = []int{123}
	r.Caption = "<b>{title}</b> custom validation"

	if err := SavePreset(path, "旧", r, cfg.Caption); err != nil {
		t.Fatalf("SavePreset overwrite: %v", err)
	}
	raw, _ := os.ReadFile(path)
	for _, want := range []string{`"custom_top"`, `"Asia/Tokyo"`, `"schedule"`, `"1h"`, `custom validation`} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Fatalf("saved file missing %q:\n%s", want, raw)
		}
	}
	// state fields must not be frozen into presets
	for _, unwanted := range []string{`"send"`, `"num"`, `"min_bookmarks"`, `"nsfw"`, `"weight"`} {
		if bytes.Contains(raw, []byte(unwanted)) {
			t.Fatalf("saved preset should not contain state field %s:\n%s", unwanted, raw)
		}
	}

	loaded, err := LoadPresets(path)
	if err != nil {
		t.Fatalf("LoadPresets after save: %v", err)
	}
	p, ok := loaded.ResolvePreset("旧")
	if !ok {
		t.Fatal("overwritten preset missing")
	}
	if p.Description != "desc" || p.Schedule != "1h" || p.TargetChatID != -100 {
		t.Fatalf("existing metadata not preserved: %+v", p)
	}
	if len(p.Tags) != 2 || p.Tags[0] != "b" || len(p.ExcludeTags) != 1 || p.ExcludeTags[0] != "漫画" ||
		len(p.Authors) != 1 || p.Authors[0] != 123 || p.Caption != "<b>{title}</b> custom validation" {
		t.Fatalf("saved query fields mismatch: %+v", p)
	}

	// New preset with leading @ stripped; caption equal to global is not frozen.
	r2 := cfg.DefaultPreset("direct")
	r2.Tags = []string{"新标签"}
	if err := SavePreset(path, "@新预设", r2, cfg.Caption); err != nil {
		t.Fatalf("SavePreset new: %v", err)
	}
	loaded, err = LoadPresets(path)
	if err != nil {
		t.Fatalf("LoadPresets after new save: %v", err)
	}
	p2, ok := loaded.ResolvePreset("新预设")
	if !ok || len(p2.Tags) != 1 || p2.Tags[0] != "新标签" || p2.Schedule != "" || p2.TargetChatID != 0 {
		t.Fatalf("new preset mismatch: %+v ok=%v", p2, ok)
	}
	if p2.Send != DefaultSend || p2.Num != DefaultNum || p2.MinBookmarks != DefaultMinBookmarks {
		t.Fatalf("new preset should inherit config defaults: %+v", p2)
	}

	// Missing file and directories are created.
	fresh := filepath.Join(dir, "fresh", "nested", "p.json")
	if err := SavePreset(fresh, "第一个", r2, cfg.Caption); err != nil {
		t.Fatalf("SavePreset fresh file: %v", err)
	}
	if _, err := LoadPresets(fresh); err != nil {
		t.Fatalf("LoadPresets fresh: %v", err)
	}

	// Invalid names.
	for _, name := range []string{"", "@", "bad name", "a@b"} {
		if err := SavePreset(path, name, r2, cfg.Caption); err == nil {
			t.Fatalf("name %q should be rejected", name)
		}
	}
	// Invalid resolved query (no tags/authors) must not overwrite the file.
	empty := cfg.DefaultPreset("direct")
	if err := SavePreset(path, "空", empty, cfg.Caption); err == nil || !strings.Contains(err.Error(), "tags or authors") {
		t.Fatalf("empty query save err=%v", err)
	}
	if _, ok := func() (ResolvedPreset, bool) { c, _ := LoadPresets(path); return c.ResolvePreset("空") }(); ok {
		t.Fatal("invalid preset must not be written")
	}
}
