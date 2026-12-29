package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpdatePresetSchedulePreservesFieldsAndValidates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "presets.json")
	initial := `{
  "timezone": "Asia/Tokyo",
  "custom_top": "keep-me",
  "presets": {
    "旧": {"description": "desc", "tags": ["a"], "schedule": "1h", "target_chat_id": -100, "caption": "<b>{title}</b>"}
  }
}`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	if err := UpdatePresetSchedule(path, "@旧", "2h", base); err != nil {
		t.Fatalf("UpdatePresetSchedule set: %v", err)
	}
	loaded, err := LoadPresets(path)
	if err != nil {
		t.Fatalf("LoadPresets: %v", err)
	}
	p, ok := loaded.ResolvePreset("旧")
	if !ok {
		t.Fatal("preset missing after schedule update")
	}
	if p.Schedule != "2h" || !p.ScheduleStart.Equal(base) || p.Description != "desc" || len(p.Tags) != 1 || p.Tags[0] != "a" ||
		p.TargetChatID != -100 || p.Caption != "<b>{title}</b>" {
		t.Fatalf("schedule update did not preserve fields: %+v", p)
	}
	raw, _ := os.ReadFile(path)
	for _, want := range []string{`"custom_top"`, `"Asia/Tokyo"`, `"2h"`, `"schedule_start"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("saved file missing %q:\n%s", want, raw)
		}
	}

	// Invalid cron must fail and leave the file unchanged.
	before, _ := os.ReadFile(path)
	if err := UpdatePresetSchedule(path, "旧", "1x", base); err == nil {
		t.Fatal("invalid schedule should be rejected")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatalf("file changed after invalid schedule:\n%v\n->\n%v", string(before), string(after))
	}

	// Missing preset and invalid names.
	if err := UpdatePresetSchedule(path, "不存在", "1h", base); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing preset err=%v", err)
	}
	for _, name := range []string{"", "@", "bad name", "a@b"} {
		if err := UpdatePresetSchedule(path, name, "1h", base); err == nil {
			t.Fatalf("name %q should be rejected", name)
		}
	}

	// Empty schedule clears the field.
	if err := UpdatePresetSchedule(path, "旧", "", time.Time{}); err != nil {
		t.Fatalf("UpdatePresetSchedule clear: %v", err)
	}
	loaded, err = LoadPresets(path)
	if err != nil {
		t.Fatalf("LoadPresets after clear: %v", err)
	}
	p, _ = loaded.ResolvePreset("旧")
	if p.Schedule != "" || !p.ScheduleStart.IsZero() || p.Description != "desc" || p.TargetChatID != -100 {
		t.Fatalf("schedule clear mismatch: %+v", p)
	}
}

func TestParseSchedule(t *testing.T) {
	valid := map[string]time.Duration{
		"1m":    time.Minute,
		"2h":    2 * time.Hour,
		"1d":    24 * time.Hour,
		"1h30m": 90 * time.Minute,
		" 1d ":  24 * time.Hour,
	}
	for in, want := range valid {
		got, err := ParseSchedule(in)
		if err != nil {
			t.Fatalf("ParseSchedule(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("ParseSchedule(%q)=%v, want %v", in, got, want)
		}
	}
	for _, in := range []string{"", "0m", "1x", "m", "1", "1h-", "0 9 * * *"} {
		if _, err := ParseSchedule(in); err == nil {
			t.Fatalf("ParseSchedule(%q) should fail", in)
		}
	}
}
