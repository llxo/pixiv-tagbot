package bot

import (
	"reflect"
	"strings"
	"testing"

	"pixiv-tagbot/internal/config"
)

func TestParseCommand(t *testing.T) {
	c, ok := ParseCommand(" /pick@mybot 百合 2 +星空 ")
	if !ok || c.Name != "pick" || !reflect.DeepEqual(c.Args, []string{"百合", "2", "+星空"}) {
		t.Fatalf("unexpected command: %+v ok=%v", c, ok)
	}
	if c, ok := ParseCommand("/HELP"); !ok || c.Name != "help" || len(c.Args) != 0 {
		t.Fatalf("unexpected help command: %+v ok=%v", c, ok)
	}
	for _, text := range []string{"hello", "", "/", "/@bot"} {
		if _, ok := ParseCommand(text); ok {
			t.Fatalf("text %q should not parse as command", text)
		}
	}
}

func TestParseOverridesQueryTokens(t *testing.T) {
	o, err := ParseOverrides([]string{"百合", "+yuri", "-漫画", "校园|教室", "author=123, 456,123"})
	if err != nil {
		t.Fatalf("ParseOverrides: %v", err)
	}
	if !reflect.DeepEqual(o.AddTags, []string{"百合", "yuri", "校园", "教室"}) ||
		!reflect.DeepEqual(o.AddExclude, []string{"漫画"}) ||
		!o.HasMatch || o.Match != "or" ||
		!o.HasAuthors || !reflect.DeepEqual(o.Authors, []int{123, 456}) {
		t.Fatalf("unexpected overrides: %+v", o)
	}

	o2, err := ParseOverrides([]string{"百合", "校园"})
	if err != nil || !reflect.DeepEqual(o2.AddTags, []string{"百合", "校园"}) || o2.HasMatch {
		t.Fatalf("plain tags overrides=%+v err=%v", o2, err)
	}

	// State-like parameters are rejected with guidance to the settings panel.
	stateArgs := [][]string{
		{"num=2"}, {"weight=views"}, {"min=1000"}, {"min_bookmarks=1000"},
		{"send=document"}, {"nsfw=r18"}, {"unknown=1"},
	}
	for _, args := range stateArgs {
		_, err := ParseOverrides(args)
		if err == nil || !strings.Contains(err.Error(), "设置") {
			t.Fatalf("args %v err=%v want settings guidance", args, err)
		}
	}
	bad := [][]string{{"author=0"}, {"author=abc"}, {"author="}, {"+"}, {"-"}, {"百合|"}}
	for _, args := range bad {
		if _, err := ParseOverrides(args); err == nil {
			t.Fatalf("args %v should fail", args)
		}
	}
}

func TestApplyOverridesDoesNotMutatePreset(t *testing.T) {
	r := config.ResolvedPreset{Name: "x", Tags: []string{"風景"}, Authors: []int{1}, ExcludeTags: []string{"a"}, Num: 1, Weight: "bookmarks", MinBookmarks: 500, Match: "and", NSFW: "off", Send: "photo", MaxPages: 20, MaxItems: 500, DedupeDays: 30}
	o, _ := ParseOverrides([]string{"+星空", "-漫画", "author=9,8"})
	out := ApplyOverrides(r, o)
	if !reflect.DeepEqual(out.Tags, []string{"風景", "星空"}) ||
		!reflect.DeepEqual(out.ExcludeTags, []string{"a", "漫画"}) ||
		!reflect.DeepEqual(out.Authors, []int{9, 8}) {
		t.Fatalf("unexpected applied preset: %+v", out)
	}
	if !reflect.DeepEqual(r.Tags, []string{"風景"}) || !reflect.DeepEqual(r.ExcludeTags, []string{"a"}) || !reflect.DeepEqual(r.Authors, []int{1}) {
		t.Fatalf("original preset mutated: %+v", r)
	}
	if err := config.ValidateResolved(out); err != nil {
		t.Fatalf("applied preset invalid: %v", err)
	}
}
