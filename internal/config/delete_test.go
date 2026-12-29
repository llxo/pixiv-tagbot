package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeletePresetPreservesOthers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "presets.json")
	initial := `{
  "timezone": "Asia/Tokyo",
  "custom_top": "keep-me",
  "presets": {
    "要删的": {"description": "desc", "tags": ["a"], "schedule": "1h", "target_chat_id": -100, "caption": "<b>{title}</b>"},
    "保留": {"tags": ["b"]}
  }
}`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := DeletePreset(path, "@要删的"); err != nil {
		t.Fatalf("DeletePreset: %v", err)
	}
	loaded, err := LoadPresets(path)
	if err != nil {
		t.Fatalf("LoadPresets: %v", err)
	}
	if _, ok := loaded.ResolvePreset("要删的"); ok {
		t.Fatal("deleted preset still present")
	}
	if _, ok := loaded.ResolvePreset("保留"); !ok {
		t.Fatal("other preset should be preserved")
	}
	raw, _ := os.ReadFile(path)
	for _, want := range []string{`"custom_top"`, `"Asia/Tokyo"`, `"保留"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("saved file missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), "要删的") {
		t.Fatalf("deleted preset still in file:\n%s", raw)
	}

	// Missing preset leaves the file unchanged.
	before, _ := os.ReadFile(path)
	if err := DeletePreset(path, "不存在"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing preset err=%v", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("file changed after failed delete")
	}

	for _, name := range []string{"", "@", "bad name", "a@b"} {
		if err := DeletePreset(path, name); err == nil {
			t.Fatalf("name %q should be rejected", name)
		}
	}
}
