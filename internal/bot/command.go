package bot

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"pixiv-tagbot/internal/config"
	"pixiv-tagbot/internal/filter"
	"pixiv-tagbot/internal/l10n"
)

// Command is a parsed Telegram slash command.
type Command struct {
	Name string
	Args []string
}

// ParseCommand extracts a slash command name (lowercase, without @botname) and args.
func ParseCommand(text string) (Command, bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return Command{}, false
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return Command{}, false
	}
	head := strings.TrimPrefix(fields[0], "/")
	if i := strings.IndexByte(head, '@'); i >= 0 {
		head = head[:i]
	}
	head = strings.ToLower(strings.TrimSpace(head))
	if head == "" {
		return Command{}, false
	}
	return Command{Name: head, Args: fields[1:]}, true
}

// Overrides holds query-level tokens (tags / excludes / authors / OR mode).
// Sending state (format, count, rating, threshold, weight, default excludes)
// lives in the persistent settings store, not in commands.
type Overrides struct {
	HasMatch   bool
	Match      string
	HasAuthors bool
	Authors    []int
	AddTags    []string
	AddExclude []string
}

func addIncludeToken(o *Overrides, raw string, lang l10n.Lang) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New(l10n.T(lang, "parse.empty_tag", nil))
	}
	if strings.Contains(raw, "|") {
		parts := strings.Split(raw, "|")
		tags := make([]string, 0, len(parts))
		for _, part := range parts {
			tag := strings.TrimSpace(part)
			if tag == "" {
				return errors.New(l10n.T(lang, "parse.empty_group_tag", map[string]any{"Raw": fmt.Sprintf("%q", raw)}))
			}
			tags = append(tags, tag)
		}
		o.AddTags = append(o.AddTags, tags...)
		o.HasMatch, o.Match = true, filter.MatchOr
		return nil
	}
	o.AddTags = append(o.AddTags, raw)
	return nil
}

// ParseOverrides parses query tokens:
//   - bare word or +tag: include tag
//   - a|b: OR include tags
//   - -tag: exclude tag
//   - author=123,456: filter by author IDs
func ParseOverrides(args []string) (Overrides, error) {
	return ParseOverridesFor(l10n.DefaultLang, args)
}

// ParseOverridesFor parses query tokens with localized errors.
func ParseOverridesFor(lang l10n.Lang, args []string) (Overrides, error) {
	var o Overrides
	for _, raw := range args {
		arg := strings.TrimSpace(raw)
		if arg == "" {
			continue
		}
		switch {
		case arg == "+" || arg == "-":
			return Overrides{}, errors.New(l10n.T(lang, "parse.missing_tag_after", map[string]any{"Arg": fmt.Sprintf("%q", arg)}))
		case strings.HasPrefix(arg, "+") && len(arg) > 1:
			if err := addIncludeToken(&o, arg[1:], lang); err != nil {
				return Overrides{}, err
			}
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			tag := strings.TrimSpace(arg[1:])
			if tag == "" {
				return Overrides{}, errors.New(l10n.T(lang, "parse.empty_exclude", nil))
			}
			o.AddExclude = append(o.AddExclude, tag)
		case strings.Contains(arg, "="):
			parts := strings.SplitN(arg, "=", 2)
			key := strings.ToLower(strings.TrimSpace(parts[0]))
			val := strings.TrimSpace(parts[1])
			if val == "" {
				return Overrides{}, errors.New(l10n.T(lang, "parse.missing_value", map[string]any{"Key": key}))
			}
			if key != "author" {
				return Overrides{}, errors.New(l10n.T(lang, "parse.unsupported_param", map[string]any{"Key": fmt.Sprintf("%q", key)}))
			}
			var authors []int
			seen := map[int]bool{}
			for _, rawID := range strings.Split(val, ",") {
				rawID = strings.TrimSpace(rawID)
				if rawID == "" {
					continue
				}
				id, err := strconv.Atoi(rawID)
				if err != nil || id <= 0 {
					return Overrides{}, errors.New(l10n.T(lang, "parse.invalid_author_id", map[string]any{"ID": fmt.Sprintf("%q", rawID)}))
				}
				if !seen[id] {
					seen[id] = true
					authors = append(authors, id)
				}
			}
			if len(authors) == 0 {
				return Overrides{}, errors.New(l10n.T(lang, "parse.empty_author", nil))
			}
			o.HasAuthors, o.Authors = true, authors
		default:
			if err := addIncludeToken(&o, arg, lang); err != nil {
				return Overrides{}, err
			}
		}
	}
	return o, nil
}

// ApplyOverrides merges query tokens into a copy of the preset.
func ApplyOverrides(r config.ResolvedPreset, o Overrides) config.ResolvedPreset {
	out := r
	out.Tags = append([]string(nil), r.Tags...)
	out.Authors = append([]int(nil), r.Authors...)
	out.ExcludeTags = append([]string(nil), r.ExcludeTags...)
	if o.HasMatch {
		out.Match = o.Match
	}
	if o.HasAuthors {
		out.Authors = append([]int(nil), o.Authors...)
	}
	out.Tags = append(out.Tags, o.AddTags...)
	out.ExcludeTags = append(out.ExcludeTags, o.AddExclude...)
	return out
}
