package filter

import (
	"testing"

	"pixiv-tagbot/internal/model"
)

func baseOptions() Options {
	return Options{
		Match:        MatchAnd,
		NSFW:         NSFWOff,
		ExcludeAI:    true,
		MinBookmarks: 500,
		Male:         DefaultMaleFilter(),
	}
}

func art(bookmarks int, tags ...model.Tag) model.Artwork {
	return model.Artwork{
		ID:            1,
		Title:         "t",
		BookmarkCount: bookmarks,
		Tags:          tags,
	}
}

func TestIncludeTagsAndOrAndTranslated(t *testing.T) {
	a := art(1000,
		model.Tag{Name: "風景", TranslatedName: "landscape"},
		model.Tag{Name: "星空", TranslatedName: "starry sky"},
	)

	opts := baseOptions()
	opts.IncludeTags = []string{"風景", "星空"}
	if ok, _ := opts.Check(a); !ok {
		t.Fatal("AND include should match both tags")
	}
	opts.IncludeTags = []string{"風景", "missing"}
	if ok, _ := opts.Check(a); ok {
		t.Fatal("AND include should reject when one tag is missing")
	}

	opts.Match = MatchOr
	if ok, _ := opts.Check(a); !ok {
		t.Fatal("OR include should match one tag")
	}
	opts.IncludeTags = []string{"missing1", "missing2"}
	if ok, _ := opts.Check(a); ok {
		t.Fatal("OR include should reject when no tag matches")
	}

	opts.Match = MatchAnd
	opts.IncludeTags = []string{"  LANDSCAPE  "}
	if ok, _ := opts.Check(a); !ok {
		t.Fatal("translated_name exact match should succeed case-insensitively")
	}
}

func TestIncludeTagsExactNotSubstring(t *testing.T) {
	a := art(1000, model.Tag{Name: "女の子"})
	opts := baseOptions()
	opts.IncludeTags = []string{"女"}
	if ok, _ := opts.Check(a); ok {
		t.Fatal("include tag must be exact, not substring")
	}
}

func TestKeywordMatchedBypassesIncludeTag(t *testing.T) {
	a := art(1000, model.Tag{Name: "リサゆき"})
	opts := baseOptions()
	opts.IncludeTags = []string{"ykls"}
	if ok, _ := opts.Check(a); ok {
		t.Fatal("include tag should reject when not keyword matched")
	}
	a.KeywordMatched = true
	if ok, _ := opts.Check(a); !ok {
		t.Fatal("keyword matched artwork should pass include tag check")
	}
}

func TestExcludeTagsExactOnNameOrTranslated(t *testing.T) {
	a := art(1000,
		model.Tag{Name: "漫画", TranslatedName: "manga"},
		model.Tag{Name: "オリジナル", TranslatedName: "original"},
	)
	opts := baseOptions()

	opts.ExcludeTags = []string{"漫画"}
	if ok, _ := opts.Check(a); ok {
		t.Fatal("exclude should match original tag name")
	}
	opts.ExcludeTags = []string{"MANGA"}
	if ok, _ := opts.Check(a); ok {
		t.Fatal("exclude should match translated_name case-insensitively")
	}
	opts.ExcludeTags = []string{"漫"}
	if ok, _ := opts.Check(a); !ok {
		t.Fatal("exclude must be exact, not substring")
	}
}

func TestMaleHardFilter(t *testing.T) {
	cases := []struct {
		name string
		tags []string
		want bool // true = blocked
	}{
		{"exact english 1boy", []string{"1boy"}, true},
		{"english case insensitive", []string{"Male Focus"}, true},
		{"short bl exact", []string{"BL"}, true},
		{"bl not substring of black", []string{"black"}, false},
		{"japanese substring", []string{"かわいい男の子"}, true},
		{"japanese marker in translated", []string{"ボーイズラブ"}, true},
		{"unknown gender allowed", []string{"original", "風景"}, false},
		{"empty tags allowed", nil, false},
	}
	m := DefaultMaleFilter()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := m.Matches(tc.tags); got != tc.want {
				t.Fatalf("Matches(%v)=%v want %v", tc.tags, got, tc.want)
			}
		})
	}

	a := art(1000,
		model.Tag{Name: "オリジナル", TranslatedName: "original"},
		model.Tag{Name: "イラスト", TranslatedName: "1boy"},
	)
	opts := baseOptions()
	if ok, reason := opts.Check(a); ok {
		t.Fatalf("male marker in translated_name must block, reason=%q", reason)
	}
}

func TestNSFWRules(t *testing.T) {
	opts := baseOptions()
	for xr, want := range map[int]bool{0: true, 1: false, 2: false} {
		a := art(1000)
		a.XRestrict = xr
		if ok, _ := opts.Check(a); ok != want {
			t.Fatalf("nsfw=off x_restrict=%d: got %v want %v", xr, ok, want)
		}
	}

	opts.NSFW = NSFWR18
	for xr, want := range map[int]bool{0: true, 1: true, 2: false} {
		a := art(1000)
		a.XRestrict = xr
		if ok, _ := opts.Check(a); ok != want {
			t.Fatalf("nsfw=r18 x_restrict=%d: got %v want %v", xr, ok, want)
		}
	}

	opts.NSFW = NSFWAll
	for xr := 0; xr <= 2; xr++ {
		a := art(1000)
		a.XRestrict = xr
		if ok, _ := opts.Check(a); !ok {
			t.Fatalf("nsfw=all x_restrict=%d should pass", xr)
		}
	}
}

func TestUgoiraSkipped(t *testing.T) {
	opts := baseOptions()
	a := art(1000)
	for _, typ := range []string{"", "illust", "manga"} {
		a.Type = typ
		if ok, reason := opts.Check(a); !ok {
			t.Fatalf("type %q should pass, reason=%q", typ, reason)
		}
	}
	a.Type = "ugoira"
	if ok, reason := opts.Check(a); ok || reason != "ugoira artwork skipped" {
		t.Fatalf("ugoira should be skipped, ok=%v reason=%q", ok, reason)
	}
}

func TestExcludeTypes(t *testing.T) {
	opts := baseOptions()
	opts.ExcludeTypes = []string{"manga"}
	a := art(1000)
	a.Type = "illust"
	if ok, reason := opts.Check(a); !ok {
		t.Fatalf("illust should pass, reason=%q", reason)
	}
	a.Type = "MANGA"
	if ok, reason := opts.Check(a); ok || reason != "artwork type excluded" {
		t.Fatalf("manga should be excluded, ok=%v reason=%q", ok, reason)
	}
}

func TestLimitMaxPages(t *testing.T) {
	opts := baseOptions()
	opts.Limit = 3
	a := art(1000)
	a.Pages = make([]model.Page, 4)
	if ok, reason := opts.Check(a); ok {
		t.Fatalf("4 pages should exceed limit 3, reason=%q", reason)
	}
	a.Pages = make([]model.Page, 3)
	if ok, reason := opts.Check(a); !ok {
		t.Fatalf("3 pages should pass limit 3, reason=%q", reason)
	}
	opts.Limit = 0
	a.Pages = make([]model.Page, 31)
	if ok, reason := opts.Check(a); !ok {
		t.Fatalf("limit 0 should disable page check, reason=%q", reason)
	}
}

func TestAIAndMinBookmarks(t *testing.T) {
	opts := baseOptions()
	a := art(1000)
	a.AIType = 2
	if ok, _ := opts.Check(a); ok {
		t.Fatal("AI artwork should be excluded when exclude_ai=true")
	}
	opts.ExcludeAI = false
	if ok, _ := opts.Check(a); !ok {
		t.Fatal("AI artwork should pass when exclude_ai=false")
	}

	a = art(499)
	if ok, _ := opts.Check(a); ok {
		t.Fatal("bookmarks below min should be rejected")
	}
	a = art(500)
	if ok, _ := opts.Check(a); !ok {
		t.Fatal("bookmarks equal to min should pass")
	}
}
