package caption

import (
	"html"
	"strconv"
	"strings"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"

	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/model"
)

// DefaultTemplate is used when the config provides no caption template.
// It is channel-friendly: bold title linked to the artwork post, author line,
// and up to 5 plain-text hashtags (line omitted when there are no tags).
const DefaultTemplate = "<b><a href=\"{url}\">{title}</a></b>\n作者: <a href=\"https://www.pixiv.net/users/{author_id}\">{author}</a>\n{hashtags}"

// MaxLength is Telegram's caption length limit in characters.
const MaxLength = 1024

// MaxHashtags is how many tags {hashtags} expands to.
const MaxHashtags = 5

func formatHashtags(a model.Artwork) string {
	out := make([]string, 0, MaxHashtags)
	for _, t := range a.Tags {
		name := strings.Join(strings.Fields(t.Name), "_")
		if name == "" {
			continue
		}
		out = append(out, "#"+html.EscapeString(name))
		if len(out) == MaxHashtags {
			break
		}
	}
	return strings.Join(out, " ")
}

// RenderLang renders a caption and localizes the built-in default template.
func RenderLang(tmpl string, lang l10n.Lang, a model.Artwork, pageIndex, pageCount int) string {
	if strings.TrimSpace(tmpl) == "" || isDefaultTemplate(tmpl) {
		tmpl = l10n.T(lang, "caption.default", nil)
	}
	return Render(tmpl, a, pageIndex, pageCount)
}

func isDefaultTemplate(tmpl string) bool {
	if tmpl == DefaultTemplate {
		return true
	}
	for _, lang := range l10n.Supported() {
		if tmpl == l10n.T(lang, "caption.default", nil) {
			return true
		}
	}
	return false
}

// Render fills the caption template for one page of an artwork.
// pageIndex is 1-based. All user-controlled strings are HTML-escaped because
// messages are sent with parse_mode=HTML.
func Render(tmpl string, a model.Artwork, pageIndex, pageCount int) string {
	if strings.TrimSpace(tmpl) == "" {
		tmpl = DefaultTemplate
	}
	tagNames := make([]string, 0, len(a.Tags))
	for _, t := range a.Tags {
		if name := strings.TrimSpace(t.Name); name != "" {
			tagNames = append(tagNames, name)
		}
	}
	if pageCount <= 0 {
		pageCount = len(a.Pages)
	}
	values := []string{
		"{id}", html.EscapeString(strconv.Itoa(a.ID)),
		"{title}", html.EscapeString(a.Title),
		"{author}", html.EscapeString(a.Author),
		"{author_id}", html.EscapeString(strconv.Itoa(a.AuthorID)),
		"{url}", html.EscapeString(a.URL),
		"{tags}", html.EscapeString(strings.Join(tagNames, ", ")),
		"{hashtags}", formatHashtags(a),
		"{tag_count}", strconv.Itoa(len(tagNames)),
		"{bookmarks}", strconv.Itoa(a.BookmarkCount),
		"{views}", strconv.Itoa(a.ViewCount),
		"{pages}", strconv.Itoa(pageCount),
		"{index}", strconv.Itoa(pageIndex),
	}
	out := strings.NewReplacer(values...).Replace(tmpl)
	out = strings.TrimRight(out, "\n")
	return TruncateHTML(out, MaxLength)
}

// TruncateHTML cuts an HTML-formatted string to at most maxRunes runes without
// splitting a tag or entity, closes any still-open tags, and appends an
// ellipsis when truncation happened.
func TruncateHTML(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return "…"
	}
	type token struct {
		kind xhtml.TokenType
		raw  string
		tag  string
	}
	var tokens []token
	z := xhtml.NewTokenizer(strings.NewReader(s))
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		raw := string(z.Raw())
		tok := token{kind: tt, raw: raw}
		if tt == xhtml.StartTagToken || tt == xhtml.EndTagToken || tt == xhtml.SelfClosingTagToken {
			tok.tag = strings.ToLower(z.Token().Data)
		}
		tokens = append(tokens, tok)
	}

	closingRunes := func(stack []string) int {
		n := 0
		for _, tag := range stack {
			n += len("</") + len(tag) + 1
		}
		return n
	}
	applyStack := func(stack []string, t token) []string {
		next := append([]string(nil), stack...)
		switch t.kind {
		case xhtml.StartTagToken:
			if isVoidElement(t.tag) {
				return next
			}
			next = append(next, t.tag)
		case xhtml.EndTagToken:
			for i := len(next) - 1; i >= 0; i-- {
				if next[i] == t.tag {
					next = next[:i]
					break
				}
			}
		}
		return next
	}

	var b strings.Builder
	stack := make([]string, 0, 4)
	curRunes := 0
	for _, t := range tokens {
		nextStack := applyStack(stack, t)
		tokenRunes := utf8.RuneCountInString(t.raw)
		if curRunes+tokenRunes+closingRunes(nextStack)+1 <= maxRunes {
			b.WriteString(t.raw)
			curRunes += tokenRunes
			stack = nextStack
			continue
		}
		if t.kind == xhtml.TextToken {
			available := maxRunes - curRunes - closingRunes(stack) - 1
			if available > 0 {
				runes := []rune(t.raw)
				if len(runes) > available {
					runes = runes[:available]
				}
				b.WriteString(trimIncompleteEntity(string(runes)))
			}
		}
		break
	}
	for i := len(stack) - 1; i >= 0; i-- {
		b.WriteString("</")
		b.WriteString(stack[i])
		b.WriteString(">")
	}
	b.WriteString("…")
	return b.String()
}

var voidElements = map[string]struct{}{
	"area": {}, "base": {}, "br": {}, "col": {}, "embed": {}, "hr": {},
	"img": {}, "input": {}, "link": {}, "meta": {}, "param": {}, "source": {},
	"track": {}, "wbr": {},
}

func isVoidElement(tag string) bool {
	_, ok := voidElements[tag]
	return ok
}

// trimIncompleteEntity removes an unterminated HTML entity at the end of cut.
func trimIncompleteEntity(cut string) string {
	if amp := strings.LastIndexByte(cut, '&'); amp > strings.LastIndexByte(cut, ';') && len(cut)-amp <= 10 {
		return cut[:amp]
	}
	return cut
}
