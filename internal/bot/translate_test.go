package bot

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/tagdict"
)

func TestPickTranslatesChineseTags(t *testing.T) {
	env := newTestEnv(t, directCfg)
	entries := []tagdict.Entry{
		{Name: "初音ミク", CNName: "初音未来（VOCALOID）", Posts: 745247},
		{Name: "Hatsune Miku", CNName: "初音未来（VOCALOID）", Posts: 739248},
		{Name: "風景", CNName: "风景", Posts: 329936},
	}
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	dictPath := filepath.Join(env.dir, "tag_zh.json")
	if err := os.WriteFile(dictPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dict, err := tagdict.Load(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	env.svc.SetTagDict(dict)
	env.svc.searchCacheTTL = 0
	env.src.searchWorks = []model.Artwork{makeArt(1, "初音ミク")}

	if err := env.svc.HandleMessage(context.Background(), adminMsg("/pick 初音未来")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(env.src.lastSearchTags, ","); got != "初音ミク" {
		t.Fatalf("search tags should be translated, got %q", got)
	}
	recs := env.msg.records()
	if len(recs) != 1 || !strings.Contains(recs[0].caption, "T1") {
		t.Fatalf("translated tag should pass local filter and send: %+v", recs)
	}
	if !strings.Contains(env.msg.lastMessage(), "查询: 初音ミク") {
		t.Fatalf("feedback should show mapped query: %s", env.msg.lastMessage())
	}
}

func TestNonChineseLanguageDisablesAndUnloadsTagDict(t *testing.T) {
	env := newTestEnv(t, directCfg)
	ctx := context.Background()
	entries := []tagdict.Entry{
		{Name: "初音ミク", CNName: "初音未来（VOCALOID）", Posts: 745247},
	}
	data, _ := json.Marshal(entries)
	dictPath := filepath.Join(env.dir, "tag_zh.json")
	if err := os.WriteFile(dictPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	env.svc.SetTagDictPath(dictPath)
	if _, loaded, err := env.svc.ApplyTagDictLanguage(); err != nil || !loaded {
		t.Fatalf("zh should load dictionary: loaded=%v err=%v", loaded, err)
	}
	env.svc.searchCacheTTL = 0

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/lang en"))
	if env.svc.getTagDict() != nil {
		t.Fatal("en should unload tag dictionary")
	}
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{makeArt(1, "初音未来")}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 初音未来"))
	if got := strings.Join(env.src.lastSearchTags, ","); got != "初音未来" {
		t.Fatalf("en should not translate tags, got %q", got)
	}

	clearMsgs(env)
	_ = env.svc.HandleMessage(ctx, adminMsg("/lang zh"))
	if env.svc.getTagDict() == nil {
		t.Fatal("zh should reload tag dictionary")
	}
	clearMsgs(env)
	env.src.searchWorks = []model.Artwork{makeArt(1, "初音ミク")}
	_ = env.svc.HandleMessage(ctx, adminMsg("/pick 初音未来"))
	if got := strings.Join(env.src.lastSearchTags, ","); got != "初音ミク" {
		t.Fatalf("zh should translate tags again, got %q", got)
	}
}
