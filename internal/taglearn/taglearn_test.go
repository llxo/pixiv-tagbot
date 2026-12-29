package taglearn

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/tagdict"
)

func TestStorePersistsQueriesAndTags(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tag_learn.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 28, 21, 0, 0, 0, time.UTC)
	if err := s.RecordQuery("安达与岛村", "安達としまむら", at); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordQuery("#安达与岛村", "安達としまむら", at); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordQuery("百合", "百合", at); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordTags([]model.Tag{
		{Name: "安達としまむら", TranslatedName: "安达与岛村"},
		{Name: "百合", TranslatedName: "yuri"},
		{Name: "  ", TranslatedName: "x"},
	}, at); err != nil {
		t.Fatal(err)
	}

	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	queries, hits, tags := reloaded.Stats()
	if queries != 2 || hits != 3 || tags != 2 {
		t.Fatalf("stats=(%d,%d,%d) want (2,3,2)", queries, hits, tags)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var ff fileFormat
	if err := json.Unmarshal(data, &ff); err != nil {
		t.Fatal(err)
	}
	q := ff.Queries["安达与岛村"]
	if q.Zh != "安达与岛村" || q.Ja != "安達としまむら" || q.Count != 2 {
		t.Fatalf("query record=%+v", q)
	}
	if ff.Queries["百合"].Ja != "百合" {
		t.Fatalf("百合 query=%+v", ff.Queries["百合"])
	}
	if ff.Tags["百合"].Zh != "" {
		t.Fatalf("English fallback should not be stored as Chinese: %+v", ff.Tags["百合"])
	}
	if ff.Tags["安達としまむら"].Zh != "安达与岛村" || ff.Tags["安達としまむら"].Count != 1 {
		t.Fatalf("tag record=%+v", ff.Tags["安達としまむら"])
	}

	// A later Chinese translation fills in a previously empty zh field.
	if err := reloaded.RecordTags([]model.Tag{{Name: "百合", TranslatedName: "百合花"}}, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	again.mu.Lock()
	rec := again.tags["百合"]
	again.mu.Unlock()
	if rec.Zh != "百合花" || rec.Count != 2 {
		t.Fatalf("updated tag record=%+v", rec)
	}
}

func TestRebuildReplacesDictionaryWithLearnedMappings(t *testing.T) {
	dir := t.TempDir()
	dictPath := filepath.Join(dir, "tag_zh.json")
	// Start with an old full dictionary to prove rebuild replaces it.
	rows := []tagdict.Entry{
		{Name: "風景", CNName: "风景", Posts: 100000},
	}
	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dictPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := Load(filepath.Join(dir, "tag_learn.json"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 28, 21, 0, 0, 0, time.UTC)
	_ = store.RecordQuery("安达与岛村", "安達としまむら", at)
	_ = store.RecordQuery("裤袜", "タイツ", at)
	_ = store.RecordTags([]model.Tag{{Name: "エロ", TranslatedName: "工口"}}, at)
	_ = store.RecordTags([]model.Tag{{Name: "百合", TranslatedName: "yuri"}}, at) // no Chinese name, ignored
	// Same Chinese seen with two targets: the higher count wins.
	_ = store.RecordQuery("姐姐", "姉", at)
	_ = store.RecordQuery("姐姐", "姉", at)
	_ = store.RecordTags([]model.Tag{{Name: "お姉さん", TranslatedName: "姐姐"}}, at)

	res, err := store.Rebuild(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 4 {
		t.Fatalf("rebuild total=%d want 4", res.Total)
	}
	raw, err := os.ReadFile(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	var out []tagdict.Entry
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 4 {
		t.Fatalf("dictionary rows=%d want 4 (replace, not append)", len(out))
	}
	for _, row := range out {
		if row.Name == "風景" {
			t.Fatalf("old dictionary rows should not survive rebuild: %+v", out)
		}
	}
	d, err := tagdict.Load(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"安达与岛村": "安達としまむら",
		"裤袜":    "タイツ",
		"工口":    "エロ",
		"姐姐":    "姉",
		"百合":    "百合",
		"风景":    "风景",
	}
	for in, want := range cases {
		if got := d.ToJapanese(in); got != want {
			t.Errorf("ToJapanese(%q)=%q want %q", in, got, want)
		}
	}
	res2, err := store.Rebuild(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Total != 4 {
		t.Fatalf("second rebuild total=%d want 4", res2.Total)
	}
	backupRaw, err := os.ReadFile(filepath.Join(dir, "tag_zh.full.json"))
	if err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	var backupRows []tagdict.Entry
	if err := json.Unmarshal(backupRaw, &backupRows); err != nil {
		t.Fatal(err)
	}
	if len(backupRows) != 1 || backupRows[0].Name != "風景" {
		t.Fatalf("backup rows=%+v", backupRows)
	}
	restored, err := store.RestoreDictionary(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	if restored != 1 {
		t.Fatalf("restored=%d want 1", restored)
	}
	d2, err := tagdict.Load(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := d2.ToJapanese("风景"); got != "風景" {
		t.Fatalf("restored dict ToJapanese(风景)=%q", got)
	}
	if got := d2.ToJapanese("安达与岛村"); got != "安达与岛村" {
		t.Fatalf("compact mapping should be gone after restore: %q", got)
	}
}
