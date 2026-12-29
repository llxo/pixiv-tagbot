package caption

import (
	"strings"
	"testing"
	"unicode/utf8"

	"pixiv-tagbot/internal/model"
)

func sampleArtwork() model.Artwork {
	return model.Artwork{
		ID:            12345,
		Title:         "A <B> & \"C\"",
		Author:        "画师<名>",
		AuthorID:      999,
		URL:           "https://www.pixiv.net/artworks/12345?a=1&b=2",
		Tags:          []model.Tag{{Name: "風景"}, {Name: "星空"}},
		BookmarkCount: 1234,
		ViewCount:     5678,
		Pages:         []model.Page{{}, {}, {}},
	}
}

func TestRenderPlaceholdersAndEscaping(t *testing.T) {
	tmpl := "{id}|{title}|{author}|{author_id}|{url}|{tags}|{tag_count}|{bookmarks}|{views}|{pages}|{index}"
	got := Render(tmpl, sampleArtwork(), 2, 3)
	want := "12345|A &lt;B&gt; &amp; &#34;C&#34;|画师&lt;名&gt;|999|https://www.pixiv.net/artworks/12345?a=1&amp;b=2|風景, 星空|2|1234|5678|3|2"
	if got != want {
		t.Fatalf("Render=\n%q\nwant\n%q", got, want)
	}
}

func TestRenderDefaultTemplate(t *testing.T) {
	got := Render("", sampleArtwork(), 1, 1)
	want := "<b><a href=\"https://www.pixiv.net/artworks/12345?a=1&amp;b=2\">A &lt;B&gt; &amp; &#34;C&#34;</a></b>\n" +
		"作者: <a href=\"https://www.pixiv.net/users/999\">画师&lt;名&gt;</a>\n#風景 #星空"
	if got != want {
		t.Fatalf("default caption=\n%q\nwant\n%q", got, want)
	}
	if strings.Contains(got, "收藏") || strings.Contains(got, "{") {
		t.Fatalf("default caption should be channel-friendly with no bookmarks/raw placeholders: %q", got)
	}

	// No tags: third line is omitted and trailing newline trimmed.
	noTags := sampleArtwork()
	noTags.Tags = nil
	got = Render("", noTags, 1, 1)
	if !strings.HasSuffix(got, "作者: <a href=\"https://www.pixiv.net/users/999\">画师&lt;名&gt;</a>") || strings.Contains(got, "\n#") {
		t.Fatalf("no-tag default caption=%q", got)
	}
}

func TestHashtagsLimitAndFormatting(t *testing.T) {
	a := sampleArtwork()
	a.Tags = []model.Tag{
		{Name: "one"},
		{Name: "  "},
		{Name: "starry sky"},
		{Name: "<b>bad</b>"},
		{Name: "four"},
		{Name: "five"},
		{Name: "six"},
	}
	got := Render("{hashtags}", a, 1, 1)
	want := "#one #starry_sky #&lt;b&gt;bad&lt;/b&gt; #four #five"
	if got != want {
		t.Fatalf("hashtags=%q want %q", got, want)
	}
	if strings.Contains(got, "#six") {
		t.Fatalf("hashtags should cap at 5: %q", got)
	}
}

func TestTruncateHTMLRespectsLimitAndKeepsMarkupValid(t *testing.T) {
	long := "<b>" + strings.Repeat("あ", 2000) + "</b>"
	got := TruncateHTML(long, MaxLength)
	if n := utf8.RuneCountInString(got); n > MaxLength {
		t.Fatalf("rune count %d > %d", n, MaxLength)
	}
	if !strings.HasSuffix(got, "</b>…") {
		t.Fatalf("expected auto-closed bold tag before ellipsis, got tail %q", got[len(got)-min(30, len(got)):])
	}

	entity := strings.Repeat("a", 1020) + "&amp;tail"
	got = TruncateHTML(entity, MaxLength)
	if n := utf8.RuneCountInString(got); n > MaxLength {
		t.Fatalf("entity cut rune count %d > %d", n, MaxLength)
	}
	if strings.Contains(got, "&am") {
		t.Fatalf("broken entity in %q", got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected ellipsis, got %q", got[len(got)-min(20, len(got)):])
	}

	tagBoundary := strings.Repeat("x", 1018) + "<i>text</i>"
	got = TruncateHTML(tagBoundary, MaxLength)
	if n := utf8.RuneCountInString(got); n > MaxLength {
		t.Fatalf("tag boundary rune count %d > %d", n, MaxLength)
	}
	if strings.Contains(got, "<i>") && !strings.Contains(got, "</i>") {
		t.Fatalf("unclosed italic tag left in %q", got)
	}

	short := "<b>ok</b>"
	if got := TruncateHTML(short, MaxLength); got != short {
		t.Fatalf("short string must be unchanged, got %q", got)
	}
}
