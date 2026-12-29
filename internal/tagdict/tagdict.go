package tagdict

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode"
)

// Entry is one row exported from ffdkj's Pixiv tag translation table.
type Entry struct {
	Name   string `json:"name"`
	CNName string `json:"cn_name"`
	Posts  int    `json:"posts"`
}

type entry struct {
	name  string
	zh    string
	posts int
	cjk   bool
}

// Dict is an in-memory bidirectional Pixiv tag dictionary.
type Dict struct {
	entries []entry
	// byName maps a normalized original name to a packed value:
	// low 32 bits = best original entry index + 1,
	// high 32 bits = first Chinese translation entry index + 1 (0 if none).
	byName map[string]uint64
	// byAlias maps a normalized Chinese alias to the best entry index.
	byAlias map[string]uint32
	count   int
}

// builtinOverrides protects common original tags that double as Chinese words
// and are missing from the source table.
var builtinOverrides = map[string]string{
	"百合": "百合",
}

// Load reads a dictionary JSON file exported by scripts/export_tag_dict.py.
func Load(path string) (*Dict, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rows []Entry
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("parse tag dictionary: %w", err)
	}
	d := &Dict{
		entries: make([]entry, 0, len(rows)),
		byName:  make(map[string]uint64, len(rows)),
		byAlias: make(map[string]uint32, len(rows)),
		count:   len(rows),
	}
	for _, r := range rows {
		name := strings.TrimSpace(r.Name)
		cn := strings.TrimSpace(r.CNName)
		if name == "" {
			continue
		}
		idx := uint32(len(d.entries))
		d.entries = append(d.entries, entry{
			name:  name,
			zh:    cn,
			posts: r.Posts,
			cjk:   hasJapaneseScript(name),
		})

		nameKey := Normalize(name)
		packed, ok := d.byName[nameKey]
		if !ok {
			packed = uint64(idx + 1)
			if cn != "" {
				packed |= uint64(idx+1) << 32
			}
		} else {
			bestIdx := uint32(packed&0xffffffff) - 1
			if betterEntry(d.entries[idx], d.entries[bestIdx]) {
				packed = (packed & 0xffffffff00000000) | uint64(idx+1)
			}
			if cn != "" && packed>>32 == 0 {
				packed |= uint64(idx+1) << 32
			}
		}
		d.byName[nameKey] = packed

		if cn == "" {
			continue
		}
		for _, alias := range cnAliases(cn) {
			key := Normalize(alias)
			if key == "" {
				continue
			}
			if curIdx, exists := d.byAlias[key]; !exists || betterEntry(d.entries[idx], d.entries[curIdx]) {
				d.byAlias[key] = idx
			}
		}
	}
	return d, nil
}

// Len returns the number of loaded entries.
func (d *Dict) Len() int {
	if d == nil {
		return 0
	}
	return d.count
}

// Lookup maps a Chinese tag (or its alias) to a Pixiv tag and reports whether
// the dictionary matched it as a translation (Chinese alias or builtin
// override). Original Pixiv tags and unknown inputs return tag,false.
func (d *Dict) Lookup(tag string) (string, bool) {
	raw := strings.TrimSpace(tag)
	if d == nil || raw == "" {
		return raw, false
	}
	key := Normalize(raw)
	if name, ok := builtinOverrides[key]; ok {
		return name, true
	}
	aliasIdx, hasAlias := d.byAlias[key]
	packed, hasOrig := d.byName[key]
	switch {
	case hasAlias && hasOrig:
		origIdx := uint32(packed&0xffffffff) - 1
		if betterEntry(d.entries[origIdx], d.entries[aliasIdx]) {
			return d.entries[origIdx].name, true
		}
		return d.entries[aliasIdx].name, true
	case hasAlias:
		return d.entries[aliasIdx].name, true
	case hasOrig:
		return d.entries[uint32(packed&0xffffffff)-1].name, false
	default:
		return raw, false
	}
}

// ToJapanese maps a Chinese tag (or its alias) to a Pixiv tag. Original Pixiv
// tags and unknown inputs are returned unchanged.
func (d *Dict) ToJapanese(tag string) string {
	out, _ := d.Lookup(tag)
	return out
}

func betterEntry(a, b entry) bool {
	if a.cjk != b.cjk {
		return a.cjk
	}
	return a.posts > b.posts
}

// ToChinese returns the Chinese translation for a Pixiv tag when present.
func (d *Dict) ToChinese(tag string) string {
	raw := strings.TrimSpace(tag)
	if d == nil || raw == "" {
		return raw
	}
	if packed, ok := d.byName[Normalize(raw)]; ok {
		if zhIdx := uint32(packed >> 32); zhIdx != 0 {
			return d.entries[zhIdx-1].zh
		}
	}
	return raw
}

func hasJapaneseScript(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			return true
		}
	}
	return false
}

// Normalize trims, strips a leading #, and lowercases a tag for lookup.
func Normalize(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "#")
	return strings.ToLower(s)
}

func cnAliases(cn string) []string {
	seen := make(map[string]struct{}, 4)
	out := make([]string, 0, 4)
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}

	add(cn)
	base := cn
	for {
		b := strings.TrimSpace(base)
		if !strings.HasSuffix(b, "）") && !strings.HasSuffix(b, ")") {
			break
		}
		open := strings.LastIndexAny(b, "（(")
		if open <= 0 {
			break
		}
		base = strings.TrimSpace(b[:open])
		add(base)
		if base == b {
			break
		}
	}
	const trailing = "!！?？。.☆★・ "
	for _, s := range append([]string(nil), out...) {
		if trimmed := strings.TrimRight(s, trailing); trimmed != "" {
			add(trimmed)
		}
	}
	return out
}
