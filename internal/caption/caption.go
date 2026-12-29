package caption

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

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

var tagRe = regexp.MustCompile(`</?([a-zA-Z][a-zA-Z0-9-]*)(?:\s[^>]*)?>`)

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
	runes := []rune(s)
	n := maxRunes - 1
	for n > 0 {
		cut := string(runes[:n])
		cut = trimIncomplete(cut)
		tail := closeOpenTags(cut) + "…"
		total := utf8.RuneCountInString(cut) + utf8.RuneCountInString(tail)
		if total <= maxRunes {
			return cut + tail
		}
		n -= total - maxRunes
	}
	return "…"
}

// trimIncomplete removes an unterminated tag or entity at the end of cut.
func trimIncomplete(cut string) string {
	for {
		changed := false
		if lt := strings.LastIndex(cut, "<"); lt > strings.LastIndex(cut, ">") {
			cut = cut[:lt]
			changed = true
		}
		if amp := strings.LastIndex(cut, "&"); amp > strings.LastIndex(cut, ";") && len(cut)-amp <= 10 {
			cut = cut[:amp]
			changed = true
		}
		if !changed {
			return cut
		}
	}
}

// closeOpenTags returns closing tags for any HTML tags left open in s.
func closeOpenTags(s string) string {
	var stack []string
	for _, loc := range tagRe.FindAllStringSubmatchIndex(s, -1) {
		full := s[loc[0]:loc[1]]
		name := strings.ToLower(s[loc[2]:loc[3]])
		if strings.HasPrefix(full, "</") {
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i] == name {
					stack = stack[:i]
					break
				}
			}
			continue
		}
		if strings.HasSuffix(full, "/>") {
			continue
		}
		stack = append(stack, name)
	}
	if len(stack) == 0 {
		return ""
	}
	var sb strings.Builder
	for i := len(stack) - 1; i >= 0; i-- {
		sb.WriteString("</")
		sb.WriteString(stack[i])
		sb.WriteString(">")
	}
	return sb.String()
}
