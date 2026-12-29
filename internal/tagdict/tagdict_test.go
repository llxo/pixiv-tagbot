package tagdict

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func testDict(t *testing.T) *Dict {
	t.Helper()
	entries := []Entry{
		{Name: "初音ミク", CNName: "初音未来（VOCALOID）", Posts: 745247},
		{Name: "Hatsune Miku", CNName: "初音未来（VOCALOID）", Posts: 739248},
		{Name: "風景", CNName: "风景", Posts: 329936},
		{Name: "Scenery", CNName: "风景", Posts: 329406},
		{Name: "风景", CNName: "风景", Posts: 11789},
		{Name: "ぼっち・ざ・ろっく!", CNName: "孤独摇滚！", Posts: 131656},
		{Name: "Bocchi the Rock!", CNName: "孤独摇滚！", Posts: 131290},
		{Name: "百合", CNName: "百合", Posts: 9999999},
		{Name: "Yuri", CNName: "百合", Posts: 99999999},
		{Name: "空", CNName: "天空", Posts: 91100},
		{Name: "空(原神)", CNName: "空（原神）", Posts: 41331},
	}
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tag_zh.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestToJapaneseAliasesAndPriority(t *testing.T) {
	d := testDict(t)
	cases := map[string]string{
		"初音未来":           "初音ミク",
		"初音未来（VOCALOID）": "初音ミク",
		"风景":             "風景",
		"孤独摇滚":           "ぼっち・ざ・ろっく!",
		"孤独摇滚！":          "ぼっち・ざ・ろっく!",
		"百合":             "百合",
		"空":              "空",
		"初音ミク":           "初音ミク",
		"#风景":            "風景",
		"不存在的标签":         "不存在的标签",
	}
	for in, want := range cases {
		if got := d.ToJapanese(in); got != want {
			t.Errorf("ToJapanese(%q)=%q want %q", in, got, want)
		}
	}
	if d.Len() != 11 {
		t.Fatalf("Len=%d", d.Len())
	}
}

func TestLookupReportsDictionaryHit(t *testing.T) {
	d := testDict(t)
	cases := []struct {
		in   string
		want string
		hit  bool
	}{
		{"初音未来", "初音ミク", true},
		{"#风景", "風景", true},
		{"百合", "百合", true},
		{"初音ミク", "初音ミク", false},
		{"不存在的标签", "不存在的标签", false},
	}
	for _, tc := range cases {
		got, hit := d.Lookup(tc.in)
		if got != tc.want || hit != tc.hit {
			t.Errorf("Lookup(%q)=(%q,%v) want (%q,%v)", tc.in, got, hit, tc.want, tc.hit)
		}
	}
	if got, hit := (*Dict)(nil).Lookup("百合"); got != "百合" || hit {
		t.Errorf("nil Lookup=(%q,%v)", got, hit)
	}
}

func TestToChinese(t *testing.T) {
	d := testDict(t)
	if got := d.ToChinese("風景"); got != "风景" {
		t.Fatalf("ToChinese(風景)=%q", got)
	}
	if got := d.ToChinese("不存在"); got != "不存在" {
		t.Fatalf("unknown should pass through, got %q", got)
	}
}
