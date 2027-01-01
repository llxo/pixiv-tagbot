package bot

import (
	"fmt"
	"strings"
	"time"

	"pixiv-tagbot/internal/config"
	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/model"
)

// renderFeedbackBody builds the Rich HTML card for one picked artwork,
// excluding status line and action buttons. It avoids full-width blocks
// (dividers, tables, details, footer) so the bubble shrink-wraps its content.
func renderFeedbackBody(lang l10n.Lang, art model.Artwork, r config.ResolvedPreset, res PickResult, d artworkDelivery, repeated bool, loc *time.Location) string {
	exclude := l10n.T(lang, "common.none", nil)
	if len(r.ExcludeTags) > 0 {
		exclude = strings.Join(r.ExcludeTags, ", ")
	}
	rating := l10n.T(lang, "feedback.rating_allages", nil)
	if art.XRestrict > 0 {
		rating = "R18"
	}
	aiLabel := l10n.T(lang, "feedback.no", nil)
	if art.AIType == 2 {
		aiLabel = l10n.T(lang, "feedback.yes", nil)
	}
	url := escapeHTML(art.URL)
	authorURL := fmt.Sprintf("https://www.pixiv.net/users/%d", art.AuthorID)
	var b strings.Builder
	fmt.Fprintf(&b, "<h4><a href=\"%s\">%s</a></h4>\n", url, escapeHTML(art.Title))
	authorLine := l10n.TPlural(lang, "feedback.author_pages", len(art.Pages), map[string]any{
		"AuthorURL": escapeHTML(authorURL),
		"Author":    escapeHTML(art.Author),
		"Type":      artworkTypeLabel(art.Type, lang),
		"Pages":     len(art.Pages),
	})
	fmt.Fprintf(&b, "<p>%s</p>\n", authorLine)
	fmt.Fprintf(&b, "<p>%s</p>\n", l10n.T(lang, "feedback.bookmarks_views", map[string]any{
		"Bookmarks": art.BookmarkCount,
		"Views":     art.ViewCount,
	}))
	fmt.Fprintf(&b, "<p>%s</p>\n", l10n.T(lang, "feedback.rating_ai", map[string]any{
		"Rating": rating,
		"AI":     aiLabel,
	}))
	fmt.Fprintf(&b, "<p>%s</p>\n", escapeHTML(feedbackPublishedText(lang, art, loc)))
	fmt.Fprintf(&b, "<p>%s</p>\n", l10n.T(lang, "feedback.query_line", map[string]any{
		"Query":   escapeHTML(querySummary(lang, r)),
		"Exclude": escapeHTML(exclude),
	}))
	repeatedMark := ""
	if repeated {
		repeatedMark = l10n.T(lang, "feedback.repeated", nil)
	}
	fmt.Fprintf(&b, "<p>%s</p>\n", l10n.T(lang, "feedback.candidates", map[string]any{
		"Fetched":  res.Fetched,
		"Filtered": res.Filtered,
		"Eligible": res.Eligible,
		"Mark":     repeatedMark,
	}))
	fmt.Fprintf(&b, "<p>%s</p>", escapeHTML(d.summary(r.Send, lang)))
	return b.String()
}

func feedbackPublishedText(lang l10n.Lang, art model.Artwork, loc *time.Location) string {
	if art.PublishedAt.IsZero() {
		return fmt.Sprintf("Pixiv #%d", art.ID)
	}
	t := art.PublishedAt
	if loc != nil {
		t = t.In(loc)
	}
	return l10n.T(lang, "feedback.published_time", map[string]any{
		"Time": t.Format("2006年01月02日 15:04"),
	})
}

// renderFeedbackWithStatus appends an optional status line and the in-message
// rich action buttons to a feedback body.
func renderFeedbackWithStatus(lang l10n.Lang, body, statusHTML, publishToken, viewURL string, sent bool) string {
	var b strings.Builder
	b.WriteString(body)
	if statusHTML != "" {
		b.WriteString("\n<p>")
		b.WriteString(statusHTML)
		b.WriteString("</p>")
	}
	b.WriteString("\n<tg-button-row align=\"center\">")
	if publishToken != "" {
		fmt.Fprintf(&b, "<tg-button type=\"callback_data\" style=\"primary\" data=\"pub:%s\">%s</tg-button>",
			escapeHTML(publishToken), escapeHTML(l10n.T(lang, "feedback.buttons.publish", nil)))
	} else if sent {
		fmt.Fprintf(&b, "<tg-button type=\"callback_data\" style=\"primary\" data=\"pub:sent\">%s</tg-button>",
			escapeHTML(l10n.T(lang, "feedback.buttons.sent", nil)))
	}
	if strings.TrimSpace(viewURL) != "" {
		fmt.Fprintf(&b, "<tg-button type=\"url\" url=\"%s\">%s</tg-button>",
			escapeHTML(viewURL), escapeHTML(l10n.T(lang, "feedback.buttons.view", nil)))
	}
	fmt.Fprintf(&b, "<tg-button type=\"callback_data\" data=\"pick:again\">%s</tg-button>",
		escapeHTML(l10n.T(lang, "feedback.buttons.again", nil)))
	b.WriteString("</tg-button-row>")
	return b.String()
}
