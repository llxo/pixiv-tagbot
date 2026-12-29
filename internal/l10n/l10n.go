package l10n

import (
	"embed"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

// Lang is a supported UI language.
type Lang string

const (
	Zh Lang = "zh"
	Ja Lang = "ja"
	En Lang = "en"
)

// DefaultLang is used when no language is configured.
const DefaultLang = Zh

var supported = []Lang{Zh, Ja, En}

var tags = map[Lang]language.Tag{
	Zh: language.Chinese,
	Ja: language.Japanese,
	En: language.English,
}

//go:embed locales/*.json
var localeFS embed.FS

var (
	bundle     = mustBundle()
	localizers = mustLocalizers()
)

func mustBundle() *i18n.Bundle {
	b := i18n.NewBundle(language.Chinese)
	for _, lang := range supported {
		data, err := localeFS.ReadFile("locales/" + string(lang) + ".json")
		if err != nil {
			panic(fmt.Errorf("read locale %s: %w", lang, err))
		}
		if _, err := b.ParseMessageBytes(tags[lang], data, json.Unmarshal); err != nil {
			panic(fmt.Errorf("parse locale %s: %w", lang, err))
		}
	}
	return b
}

func mustLocalizers() map[Lang]*i18n.Localizer {
	out := make(map[Lang]*i18n.Localizer, len(supported))
	for _, lang := range supported {
		out[lang] = i18n.NewLocalizer(bundle, string(lang))
	}
	return out
}

// Parse recognizes language codes and native names.
func Parse(raw string) (Lang, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "zh", "zh-cn", "zh-hans", "cn", "chinese", "中文":
		return Zh, true
	case "ja", "ja-jp", "jp", "japanese", "日本語":
		return Ja, true
	case "en", "en-us", "en-gb", "english":
		return En, true
	}
	return "", false
}

// Valid reports whether raw is a supported language tag.
func Valid(raw string) bool {
	_, ok := Parse(raw)
	return ok
}

// FromSettings converts a stored setting to a supported language.
func FromSettings(raw string) Lang {
	if lang, ok := Parse(raw); ok {
		return lang
	}
	return DefaultLang
}

// NativeName returns the self-language name for a language.
func NativeName(lang Lang) string {
	switch lang {
	case Ja:
		return "日本語"
	case En:
		return "English"
	default:
		return "中文"
	}
}

// Supported returns a copy of supported languages in display order.
func Supported() []Lang {
	return append([]Lang(nil), supported...)
}

// T localizes one message.
func T(lang Lang, id string, data map[string]any) string {
	loc := localizers[lang]
	if loc == nil {
		loc = localizers[DefaultLang]
	}
	msg, err := loc.Localize(&i18n.LocalizeConfig{MessageID: id, TemplateData: data})
	if err != nil {
		return id
	}
	return msg
}

// TPlural localizes a message with CLDR plural selection.
func TPlural(lang Lang, id string, count int, data map[string]any) string {
	loc := localizers[lang]
	if loc == nil {
		loc = localizers[DefaultLang]
	}
	cfg := &i18n.LocalizeConfig{
		MessageID:    id,
		TemplateData: data,
		PluralCount:  count,
	}
	msg, err := loc.Localize(cfg)
	if err != nil {
		return id
	}
	return msg
}
