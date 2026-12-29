package l10n

import (
	"encoding/json"
	"strings"
	"testing"
)

var pluralKeys = map[string]bool{"zero": true, "one": true, "two": true, "few": true, "many": true, "other": true}

func flatten(prefix string, raw any, out map[string]bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		out[prefix] = true
		return
	}
	isPlural := len(m) > 0
	for k := range m {
		if !pluralKeys[k] {
			isPlural = false
			break
		}
	}
	if isPlural {
		out[prefix] = true
		return
	}
	for k, v := range m {
		id := k
		if prefix != "" {
			id = prefix + "." + k
		}
		flatten(id, v, out)
	}
}

func localeKeys(t *testing.T, lang Lang) map[string]bool {
	t.Helper()
	data, err := localeFS.ReadFile("locales/" + string(lang) + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	flatten("", raw, out)
	return out
}

func TestLocaleKeyParity(t *testing.T) {
	base := localeKeys(t, Zh)
	for _, lang := range []Lang{Ja, En} {
		got := localeKeys(t, lang)
		for id := range base {
			if !got[id] {
				t.Errorf("%s missing key %q", lang, id)
			}
		}
		for id := range got {
			if !base[id] {
				t.Errorf("%s has extra key %q", lang, id)
			}
		}
	}
}

func TestTranslateAndPlural(t *testing.T) {
	if got := T(Zh, "feedback.buttons.again", nil); got != "再来一张" {
		t.Fatalf("zh=%q", got)
	}
	if got := T(En, "feedback.buttons.again", nil); got != "Another one" {
		t.Fatalf("en=%q", got)
	}
	if got := T(Ja, "feedback.buttons.again", nil); got != "もう一枚" {
		t.Fatalf("ja=%q", got)
	}
	if got := TPlural(En, "service.delivery.pages", 1, map[string]any{"Count": 1}); got != "Sent: 1 page" {
		t.Fatalf("en singular=%q", got)
	}
	if got := TPlural(En, "service.delivery.pages", 3, map[string]any{"Count": 3}); got != "Sent: 3 pages" {
		t.Fatalf("en plural=%q", got)
	}
	if got := TPlural(Zh, "service.delivery.pages", 3, map[string]any{"Count": 3}); got != "发送: 3 页" {
		t.Fatalf("zh plural=%q", got)
	}
	if got := TPlural(Ja, "service.delivery.pages", 3, map[string]any{"Count": 3}); got != "送信: 3 ページ" {
		t.Fatalf("ja plural=%q", got)
	}
	if strings.Contains(T(En, "settings.panel_html", map[string]any{}), "发送格式") {
		t.Fatal("en panel contains Chinese")
	}
}

func TestParseAndFallback(t *testing.T) {
	cases := map[string]Lang{
		"zh": Zh, "zh-CN": Zh, "中文": Zh,
		"ja": Ja, "ja-JP": Ja, "日本語": Ja,
		"en": En, "en-US": En, "English": En,
	}
	for raw, want := range cases {
		got, ok := Parse(raw)
		if !ok || got != want {
			t.Errorf("Parse(%q)=%q,%v want %q", raw, got, ok, want)
		}
	}
	if _, ok := Parse("fr"); ok {
		t.Fatal("fr should not be supported")
	}
	if got := FromSettings("fr"); got != DefaultLang {
		t.Fatalf("fallback=%q want %q", got, DefaultLang)
	}
	if got := T(Lang("fr"), "common.cancel", nil); got != "取消" {
		t.Fatalf("unknown lang message=%q", got)
	}
}
