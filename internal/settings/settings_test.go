package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadMissingUsesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	st, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := st.Get()
	want := Default()
	if got.Send != want.Send || got.Num != want.Num || got.NSFW != want.NSFW ||
		got.MinBookmarks != want.MinBookmarks || got.Limit != 3 || got.Weight != want.Weight ||
		len(got.ExcludeTags) != 0 || !reflect.DeepEqual(got.ExcludeTypes, []string{"manga"}) || got.Language != "zh" {
		t.Fatalf("defaults=%+v want %+v", got, want)
	}
}

func TestUpdatePersistsAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "settings.json")
	st, _ := Load(path)
	updated, err := st.Update(func(s *Settings) error {
		s.Send = SendBoth
		s.Num = 3
		s.NSFW = "r18"
		s.MinBookmarks = 1000
		s.Limit = 5
		s.Weight = "views"
		s.ExcludeTags = []string{" 漫画 ", "漫画", "guro", ""}
		s.ExcludeTypes = []string{" MANGA ", "manga", ""}
		s.Language = " EN-us "
		return nil
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Send != SendBoth || updated.Num != 3 || updated.NSFW != "r18" ||
		updated.MinBookmarks != 1000 || updated.Limit != 5 || updated.Weight != "views" ||
		!reflect.DeepEqual(updated.ExcludeTags, []string{"漫画", "guro"}) ||
		!reflect.DeepEqual(updated.ExcludeTypes, []string{"manga"}) || updated.Language != "en" {
		t.Fatalf("updated=%+v", updated)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), `"both"`) {
		t.Fatalf("settings not persisted: err=%v raw=%s", err, raw)
	}

	st2, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := st2.Get(); !reflect.DeepEqual(got, updated) {
		t.Fatalf("reloaded=%+v want %+v", got, updated)
	}
}

func TestUpdateRejectsInvalidAndKeepsOld(t *testing.T) {
	st, _ := Load(filepath.Join(t.TempDir(), "settings.json"))
	before := st.Get()
	bad := []func(*Settings) error{
		func(s *Settings) error { s.Send = "media"; return nil },
		func(s *Settings) error { s.Num = 0; return nil },
		func(s *Settings) error { s.NSFW = "bad"; return nil },
		func(s *Settings) error { s.MinBookmarks = -1; return nil },
		func(s *Settings) error { s.Limit = -1; return nil },
		func(s *Settings) error { s.Weight = "likes"; return nil },
		func(s *Settings) error { s.ExcludeTypes = []string{"novel"}; return nil },
		func(s *Settings) error { s.Language = "fr"; return nil },
	}
	for i, fn := range bad {
		if _, err := st.Update(fn); err == nil {
			t.Fatalf("case %d should fail", i)
		}
		if got := st.Get(); !reflect.DeepEqual(got, before) {
			t.Fatalf("case %d mutated state: %+v", i, got)
		}
	}
}

func TestLoadInvalidFileErrors(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(p, []byte("{bad"), 0o644)
	if _, err := Load(p); err == nil {
		t.Fatal("corrupt json should error")
	}
	p2 := filepath.Join(dir, "invalid.json")
	_ = os.WriteFile(p2, []byte(`{"send":"weird"}`), 0o644)
	if _, err := Load(p2); err == nil {
		t.Fatal("invalid fields should error")
	}
}

func TestGetReturnsCopy(t *testing.T) {
	st, _ := Load("")
	st.Update(func(s *Settings) error {
		s.ExcludeTags = []string{"a"}
		s.ExcludeTypes = []string{"illust"}
		return nil
	})
	got := st.Get()
	got.ExcludeTags[0] = "changed"
	got.ExcludeTypes[0] = "changed"
	if again := st.Get(); again.ExcludeTags[0] != "a" || again.ExcludeTypes[0] != "illust" {
		t.Fatalf("store mutated by caller: %+v", again)
	}
}
