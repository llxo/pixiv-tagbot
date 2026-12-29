package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenamePresetPreservesFieldsAndRejectsDuplicates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "presets.json")
	initial := `{
  "timezone": "Asia/Tokyo",
  "custom_top": "keep-me",
  "presets": {
    "旧": {"description": "desc", "tags": ["a"], "schedule": "1h", "target_chat_id": -100, "caption": "<b>{title}</b>"},
    "已有": {"tags": ["b"]}
  }
}`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := RenamePreset(path, "@旧", "新"); err != nil {
		t.Fatalf("RenamePreset: %v", err)
	}
	loaded, err := LoadPresets(path)
	if err != nil {
		t.Fatalf("LoadPresets: %v", err)
	}
	if _, ok := loaded.ResolvePreset("旧"); ok {
		t.Fatal("old preset name should be removed")
	}
	p, ok := loaded.ResolvePreset("新")
	if !ok {
		t.Fatal("renamed preset missing")
	}
	if p.Description != "desc" || len(p.Tags) != 1 || p.Tags[0] != "a" || p.Schedule != "1h" ||
		p.TargetChatID != -100 || p.Caption != "<b>{title}</b>" {
		t.Fatalf("rename did not preserve fields: %+v", p)
	}
	raw, _ := os.ReadFile(path)
	for _, want := range []string{`"custom_top"`, `"Asia/Tokyo"`, `"已有"`, `"新"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("saved file missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), `"旧"`) {
		t.Fatalf("old preset key still in file:\n%s", raw)
	}

	// Renaming to the same name is a no-op.
	if err := RenamePreset(path, "新", "@新"); err != nil {
		t.Fatalf("same-name rename: %v", err)
	}

	// Duplicate target must fail without changing the file.
	before, _ := os.ReadFile(path)
	if err := RenamePreset(path, "新", "已有"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate rename err=%v", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("file changed after failed rename")
	}

	// Missing source and invalid names.
	if err := RenamePreset(path, "不存在", "x"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing preset err=%v", err)
	}
	for _, pair := range [][2]string{{"", "x"}, {"新", ""}, {"新", "bad name"}, {"a@b", "x"}, {"新", "a@b"}} {
		if err := RenamePreset(path, pair[0], pair[1]); err == nil {
			t.Fatalf("rename %q -> %q should be rejected", pair[0], pair[1])
		}
	}
}
