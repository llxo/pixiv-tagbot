package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/settings"
	"pixiv-tagbot/internal/tagdict"
	"pixiv-tagbot/internal/taglearn"
)

func TestTagLearnRecordsQueryAndSentTags(t *testing.T) {
	env := newTestEnv(t, directCfg)
	entries := []tagdict.Entry{
		{Name: "安達としまむら", CNName: "安达与岛村", Posts: 100000},
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	dictPath := filepath.Join(env.dir, "tag_zh.json")
	if err := os.WriteFile(dictPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	dict, err := tagdict.Load(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	env.svc.SetTagDict(dict)
	env.svc.SetTagDictPath(dictPath)
	learnPath := filepath.Join(env.dir, "tag_learn.json")
	learn, err := taglearn.Load(learnPath)
	if err != nil {
		t.Fatal(err)
	}
	env.svc.SetTagLearn(learn)
	env.svc.searchCacheTTL = 0
	ctx := context.Background()

	art := makeArt(11, "安達としまむら", "百合")
	art.Tags[0].TranslatedName = "安达与岛村"
	art.Tags[1].TranslatedName = "yuri"
	env.src.searchWorks = []model.Artwork{art}
	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 安达与岛村")); err != nil {
		t.Fatal(err)
	}
	if len(env.msg.records()) != 1 {
		t.Fatalf("expected artwork sent, records=%+v msg=%q", env.msg.records(), env.msg.lastMessage())
	}
	reloaded, err := taglearn.Load(learnPath)
	if err != nil {
		t.Fatal(err)
	}
	queries, hits, tags := reloaded.Stats()
	if queries != 1 || hits != 1 || tags != 2 {
		t.Fatalf("stats=(%d,%d,%d) want (1,1,2)", queries, hits, tags)
	}
	data, err := os.ReadFile(learnPath)
	if err != nil {
		t.Fatal(err)
	}
	var ff struct {
		Queries map[string]taglearn.QueryRecord `json:"queries"`
		Tags    map[string]taglearn.TagRecord   `json:"tags"`
	}
	if err := json.Unmarshal(data, &ff); err != nil {
		t.Fatal(err)
	}
	if q := ff.Queries["安达与岛村"]; q.Zh != "安达与岛村" || q.Ja != "安達としまむら" || q.Count != 1 {
		t.Fatalf("query record=%+v", q)
	}
	if rec := ff.Tags["安達としまむら"]; rec.Zh != "安达与岛村" || rec.Count != 1 {
		t.Fatalf("tag record=%+v", rec)
	}
	if rec := ff.Tags["百合"]; rec.Zh != "" {
		t.Fatalf("English fallback should not be stored: %+v", rec)
	}

	// 百合 -> 百合 is a builtin override hit and must be recorded too.
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{makeArt(12, "百合")}
	if err := env.svc.HandleMessage(ctx, adminMsg("/pick 百合")); err != nil {
		t.Fatal(err)
	}
	reloaded, err = taglearn.Load(learnPath)
	if err != nil {
		t.Fatal(err)
	}
	queries, hits, _ = reloaded.Stats()
	if queries != 2 || hits != 2 {
		t.Fatalf("stats after 百合=(%d,%d) want (2,2)", queries, hits)
	}
	data, _ = os.ReadFile(learnPath)
	if err := json.Unmarshal(data, &ff); err != nil {
		t.Fatal(err)
	}
	if q := ff.Queries["百合"]; q.Ja != "百合" || q.Count != 1 {
		t.Fatalf("百合 query record=%+v", q)
	}

	// /tagdict opens a rich panel with inline buttons.
	clearMsgs(env)
	if err := env.svc.HandleMessage(ctx, adminMsg("/tagdict")); err != nil {
		t.Fatal(err)
	}
	msg := env.msg.lastMessage()
	for _, want := range []string{
		"查询映射：<b>2</b> 条",
		"命中次数：<b>2</b> 次",
		"作品标签：<b>2</b> 条",
		`data="tagdict:download"`,
		`data="tagdict:rebuild"`,
		`data="tagdict:restore"`,
		">下载词表<",
		">重建词表<",
		">还原词库<",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("/tagdict panel missing %q: %q", want, msg)
		}
	}

	// Rebuild button replaces the dictionary with the compact learned table.
	clearMsgs(env)
	if err := env.svc.HandleCallbackQuery(ctx, adminCallback(tagdictRebuildCallback)); err != nil {
		t.Fatal(err)
	}
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "词表已重建：生成 2 条映射") {
		t.Fatalf("rebuild callback message=%q", msg)
	}
	if edit := env.msg.lastEdit(); edit.text != "" {
		t.Fatalf("rebuild callback should not edit panel: %+v", edit)
	}
	compact, err := tagdict.Load(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	if compact.Len() != 2 {
		t.Fatalf("compact dictionary entries=%d want 2", compact.Len())
	}
	if got := compact.ToJapanese("安达与岛村"); got != "安達としまむら" {
		t.Fatalf("compact dictionary lost learned mapping: %q", got)
	}

	// Restore button brings back the full dictionary backup.
	if err := env.svc.HandleCallbackQuery(ctx, adminCallback(tagdictRestoreCallback)); err != nil {
		t.Fatal(err)
	}
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "词库已还原：1 条映射") {
		t.Fatalf("restore callback message=%q", msg)
	}
	rawRestored, err := os.ReadFile(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	var restoredRows []tagdict.Entry
	if err := json.Unmarshal(rawRestored, &restoredRows); err != nil {
		t.Fatal(err)
	}
	if len(restoredRows) != 1 || restoredRows[0].Name != "安達としまむら" {
		t.Fatalf("restored dictionary rows=%+v", restoredRows)
	}

	// Download button fetches CSV, installs full dictionary and backup, reloads.
	dictSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"name":"新标签","cn_name":"新译名","posts":4321},{"name":"風景","cn_name":"风景","posts":100000}]`))
	}))
	defer dictSrv.Close()
	oldURL, oldClient := tagDictSourceURL, tagDictHTTPClient
	tagDictSourceURL = dictSrv.URL
	tagDictHTTPClient = dictSrv.Client()
	defer func() {
		tagDictSourceURL = oldURL
		tagDictHTTPClient = oldClient
	}()
	clearMsgs(env)
	if err := env.svc.HandleCallbackQuery(ctx, adminCallback(tagdictDownloadCallback)); err != nil {
		t.Fatal(err)
	}
	if msg := env.msg.lastMessage(); !strings.Contains(msg, "词表已下载：2 条映射") {
		t.Fatalf("download callback message=%q", msg)
	}
	if edit := env.msg.lastEdit(); edit.text != "" {
		t.Fatalf("download callback should not edit panel: %+v", edit)
	}
	downloaded, err := tagdict.Load(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	if downloaded.Len() != 2 {
		t.Fatalf("downloaded dictionary entries=%d want 2", downloaded.Len())
	}
	if got := downloaded.ToJapanese("新译名"); got != "新标签" {
		t.Fatalf("downloaded dictionary ToJapanese(新译名)=%q", got)
	}
	backupRaw, err := os.ReadFile(filepath.Join(env.dir, "tag_zh.full.json"))
	if err != nil {
		t.Fatalf("download backup missing: %v", err)
	}
	var backupRows []tagdict.Entry
	if err := json.Unmarshal(backupRaw, &backupRows); err != nil {
		t.Fatal(err)
	}
	if len(backupRows) != 2 {
		t.Fatalf("download backup rows=%d want 2", len(backupRows))
	}
	for _, tc := range []struct{ lang, btn string }{
		{"zh", "下载词表"},
		{"ja", "辞書をダウンロード"},
		{"en", "Download dictionary"},
	} {
		if _, err := env.settings.Update(func(st *settings.Settings) error {
			st.Language = tc.lang
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		clearMsgs(env)
		if err := env.svc.HandleMessage(ctx, adminMsg("/tagdict")); err != nil {
			t.Fatal(err)
		}
		if msg := env.msg.lastMessage(); !strings.Contains(msg, ">"+tc.btn+"<") {
			t.Fatalf("lang=%s panel missing %q: %q", tc.lang, tc.btn, msg)
		}
	}
}
