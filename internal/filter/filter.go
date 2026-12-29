package filter

import (
	"strings"

	"pixiv-tagbot/internal/model"
)

const (
	MatchAnd = "and"
	MatchOr  = "or"

	NSFWOff = "off"
	NSFWR18 = "r18"
	NSFWAll = "all"
)

// MaleFilter is the global hard filter for male-coded tags.
// Text markers use substring matching (Japanese markers), exact markers use
// case-insensitive full-tag equality (English markers).
type MaleFilter struct {
	TextMarkers  []string
	ExactMarkers []string
}

// DefaultMaleFilter returns the marker lists agreed in the design spec.
func DefaultMaleFilter() MaleFilter {
	return MaleFilter{
		TextMarkers: []string{
			"男の子",
			"男の娘",
			"男性",
			"男子",
			"少年",
			"美少年",
			"青年",
			"お兄さん",
			"おにいさん",
			"兄",
			"弟",
			"おじさん",
			"おっさん",
			"筋肉男",
			"腐向け",
			"ボーイズラブ",
		},
		ExactMarkers: []string{
			"male",
			"man",
			"men",
			"boy",
			"boys",
			"1boy",
			"2boys",
			"3boys",
			"multiple boys",
			"male focus",
			"bl",
		},
	}
}

// NormalizeTag trims and lowercases a tag for comparison.
func NormalizeTag(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// Options describes all local content filters for one pick.
type Options struct {
	IncludeTags  []string
	Match        string // and | or
	ExcludeTags  []string
	ExcludeTypes []string // illust | manga | ugoira
	NSFW         string   // off | r18 | all
	ExcludeAI    bool
	MinBookmarks int
	Limit        int // max pages per artwork; 0 disables the check
	Male         MaleFilter
}

// Matches reports whether any tag text triggers the male hard filter.
func (m MaleFilter) Matches(tags []string) bool {
	exact := make(map[string]struct{}, len(m.ExactMarkers))
	for _, marker := range m.ExactMarkers {
		if norm := NormalizeTag(marker); norm != "" {
			exact[norm] = struct{}{}
		}
	}
	textMarkers := make([]string, 0, len(m.TextMarkers))
	for _, marker := range m.TextMarkers {
		if norm := NormalizeTag(marker); norm != "" {
			textMarkers = append(textMarkers, norm)
		}
	}
	for _, raw := range tags {
		tag := NormalizeTag(raw)
		if tag == "" {
			continue
		}
		if _, ok := exact[tag]; ok {
			return true
		}
		for _, marker := range textMarkers {
			if strings.Contains(tag, marker) {
				return true
			}
		}
	}
	return false
}

// Check applies all filters to an artwork and returns whether it is allowed.
func (o Options) Check(a model.Artwork) (bool, string) {
	if a.Type == "ugoira" {
		return false, "ugoira artwork skipped"
	}
	artType := NormalizeTag(a.Type)
	for _, excluded := range o.ExcludeTypes {
		if artType != "" && artType == NormalizeTag(excluded) {
			return false, "artwork type excluded"
		}
	}
	tagTexts := make([]string, 0, len(a.Tags)*2)
	tagSet := make(map[string]struct{}, len(a.Tags)*2)
	for _, t := range a.Tags {
		for _, s := range []string{t.Name, t.TranslatedName} {
			norm := NormalizeTag(s)
			if norm == "" {
				continue
			}
			tagTexts = append(tagTexts, s)
			tagSet[norm] = struct{}{}
		}
	}

	if len(o.IncludeTags) > 0 && !a.KeywordMatched {
		include := make([]string, 0, len(o.IncludeTags))
		for _, t := range o.IncludeTags {
			if norm := NormalizeTag(t); norm != "" {
				include = append(include, norm)
			}
		}
		if len(include) > 0 {
			if o.Match == MatchOr {
				hit := false
				for _, need := range include {
					if _, ok := tagSet[need]; ok {
						hit = true
						break
					}
				}
				if !hit {
					return false, "matched none of the include tags"
				}
			} else {
				for _, need := range include {
					if _, ok := tagSet[need]; !ok {
						return false, "missing required include tags"
					}
				}
			}
		}
	}

	for _, t := range o.ExcludeTags {
		if norm := NormalizeTag(t); norm != "" {
			if _, ok := tagSet[norm]; ok {
				return false, "matched an excluded tag"
			}
		}
	}

	if o.Male.Matches(tagTexts) {
		return false, "matched male tag filter"
	}

	switch o.NSFW {
	case NSFWAll:
	case NSFWR18:
		if a.XRestrict > 1 {
			return false, "R-18G excluded by NSFW rule"
		}
	default: // off and unknown values behave as off
		if a.XRestrict != 0 {
			return false, "NSFW excluded"
		}
	}

	if o.ExcludeAI && a.AIType == 2 {
		return false, "AI artwork excluded"
	}

	if a.BookmarkCount < o.MinBookmarks {
		return false, "bookmarks below threshold"
	}

	if o.Limit > 0 && len(a.Pages) > o.Limit {
		return false, "page count exceeds limit"
	}

	return true, ""
}
