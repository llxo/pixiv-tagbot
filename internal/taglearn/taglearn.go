package taglearn

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"pixiv-tagbot/internal/model"
	"pixiv-tagbot/internal/tagdict"
)

// QueryRecord is one Chinese->Japanese translation hit observed in a query.
type QueryRecord struct {
	Zh    string    `json:"zh"`
	Ja    string    `json:"ja"`
	Count int       `json:"count"`
	Last  time.Time `json:"last"`
}

// TagRecord is one Pixiv tag seen on a successfully sent artwork.
type TagRecord struct {
	Ja    string    `json:"ja"`
	Zh    string    `json:"zh,omitempty"`
	Count int       `json:"count"`
	Last  time.Time `json:"last"`
}

type fileFormat struct {
	Version int                    `json:"version"`
	Queries map[string]QueryRecord `json:"queries"`
	Tags    map[string]TagRecord   `json:"tags"`
}

// Store persists tag translation learning records as JSON.
type Store struct {
	mu      sync.Mutex
	path    string
	queries map[string]QueryRecord
	tags    map[string]TagRecord
}

// Load reads the learning file. A missing file yields an empty store.
func Load(path string) (*Store, error) {
	s := &Store{
		path:    strings.TrimSpace(path),
		queries: make(map[string]QueryRecord),
		tags:    make(map[string]TagRecord),
	}
	if s.path == "" {
		return s, nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("read tag learning file: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return s, nil
	}
	var ff fileFormat
	if err := json.Unmarshal(data, &ff); err != nil {
		return nil, fmt.Errorf("parse tag learning file: %w", err)
	}
	if ff.Queries != nil {
		s.queries = ff.Queries
	}
	if ff.Tags != nil {
		s.tags = ff.Tags
	}
	return s, nil
}

// Path returns the backing file path.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// RecordQuery records one dictionary hit for a Chinese query tag.
func (s *Store) RecordQuery(zh, ja string, at time.Time) error {
	if s == nil {
		return nil
	}
	zh = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(zh), "#"))
	ja = strings.TrimSpace(ja)
	key := tagdict.Normalize(zh)
	if key == "" || ja == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.queries[key]
	rec.Zh = zh
	rec.Ja = ja
	rec.Count++
	rec.Last = at
	s.queries[key] = rec
	return s.saveLocked()
}

// RecordTags records tags of one successfully sent artwork. Only Chinese
// translated names are retained; English fallbacks are ignored.
func (s *Store) RecordTags(tags []model.Tag, at time.Time) error {
	if s == nil || len(tags) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, t := range tags {
		name := strings.TrimSpace(t.Name)
		if name == "" {
			continue
		}
		rec := s.tags[name]
		rec.Ja = name
		if zh := strings.TrimSpace(t.TranslatedName); zh != "" && hasHan(zh) && rec.Zh == "" {
			rec.Zh = zh
		}
		rec.Count++
		rec.Last = at
		s.tags[name] = rec
		changed = true
	}
	if !changed {
		return nil
	}
	return s.saveLocked()
}

// Stats returns the number of query mappings, total query hits and number of
// recorded artwork tags.
func (s *Store) Stats() (queries, queryHits, tags int) {
	if s == nil {
		return 0, 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	queries = len(s.queries)
	for _, rec := range s.queries {
		queryHits += rec.Count
	}
	return queries, queryHits, len(s.tags)
}

// RebuildResult summarizes one dictionary rebuild.
type RebuildResult struct {
	Total int
}

// Rebuild replaces the dictionary JSON at dictPath with a compact table
// generated only from learned Chinese->Japanese mappings.
func (s *Store) Rebuild(dictPath string) (RebuildResult, error) {
	dictPath = strings.TrimSpace(dictPath)
	if dictPath == "" {
		return RebuildResult{}, errors.New("tag dictionary path is not configured")
	}
	if s == nil {
		return RebuildResult{}, errors.New("tag learning is disabled")
	}
	s.mu.Lock()
	queries := make([]QueryRecord, 0, len(s.queries))
	for _, rec := range s.queries {
		queries = append(queries, rec)
	}
	tagRecs := make([]TagRecord, 0, len(s.tags))
	for _, rec := range s.tags {
		tagRecs = append(tagRecs, rec)
	}
	s.mu.Unlock()
	sort.Slice(queries, func(i, j int) bool { return queries[i].Zh < queries[j].Zh })
	sort.Slice(tagRecs, func(i, j int) bool { return tagRecs[i].Ja < tagRecs[j].Ja })

	type candidate struct {
		zh    string
		ja    string
		count int
	}
	picked := make(map[string]*candidate)
	add := func(zh, ja string, count int) {
		zh = strings.TrimSpace(zh)
		ja = strings.TrimSpace(ja)
		if zh == "" || ja == "" || !hasHan(zh) {
			return
		}
		key := tagdict.Normalize(zh)
		if key == "" {
			return
		}
		c, ok := picked[key]
		if !ok {
			picked[key] = &candidate{zh: zh, ja: ja, count: count}
			return
		}
		if c.ja == ja {
			if count > c.count {
				c.zh, c.count = zh, count
			}
			return
		}
		if count > c.count {
			c.zh, c.ja, c.count = zh, ja, count
		}
	}
	for _, rec := range queries {
		add(rec.Zh, rec.Ja, rec.Count)
	}
	for _, rec := range tagRecs {
		if rec.Zh != "" {
			add(rec.Zh, rec.Ja, rec.Count)
		}
	}

	keys := make([]string, 0, len(picked))
	for key := range picked {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return RebuildResult{}, errors.New("no learning records available yet")
	}

	rows := make([]tagdict.Entry, 0, len(keys))
	for _, key := range keys {
		c := picked[key]
		rows = append(rows, tagdict.Entry{
			Name:   c.ja,
			CNName: c.zh,
			Posts:  c.count,
		})
	}
	out, err := json.Marshal(rows)
	if err != nil {
		return RebuildResult{Total: len(rows)}, fmt.Errorf("marshal tag dictionary: %w", err)
	}
	backup := fullBackupPath(dictPath)
	if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
		if cur, readErr := os.ReadFile(dictPath); readErr == nil && len(cur) > 0 {
			if backupErr := writeFileAtomic(backup, cur); backupErr != nil {
				return RebuildResult{Total: len(rows)}, fmt.Errorf("back up full dictionary: %w", backupErr)
			}
		}
	}
	if err := writeFileAtomic(dictPath, out); err != nil {
		return RebuildResult{Total: len(rows)}, err
	}
	return RebuildResult{Total: len(rows)}, nil
}

// RestoreDictionary replaces the dictionary at dictPath with the full
// dictionary backup saved on the first rebuild.
func (s *Store) RestoreDictionary(dictPath string) (int, error) {
	dictPath = strings.TrimSpace(dictPath)
	if dictPath == "" {
		return 0, errors.New("tag dictionary path is not configured")
	}
	raw, err := os.ReadFile(fullBackupPath(dictPath))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, errors.New("no full dictionary backup to restore")
		}
		return 0, fmt.Errorf("read dictionary backup: %w", err)
	}
	var rows []tagdict.Entry
	if err := json.Unmarshal(raw, &rows); err != nil {
		return 0, fmt.Errorf("parse dictionary backup: %w", err)
	}
	if err := writeFileAtomic(dictPath, raw); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// InstallDictionary replaces both the active dictionary and its full backup
// with rows downloaded from the upstream table.
func InstallDictionary(dictPath string, rows []tagdict.Entry) (int, error) {
	dictPath = strings.TrimSpace(dictPath)
	if dictPath == "" {
		return 0, errors.New("tag dictionary path is not configured")
	}
	out, err := json.Marshal(rows)
	if err != nil {
		return 0, fmt.Errorf("marshal tag dictionary: %w", err)
	}
	if err := writeFileAtomic(fullBackupPath(dictPath), out); err != nil {
		return 0, fmt.Errorf("write full dictionary backup: %w", err)
	}
	if err := writeFileAtomic(dictPath, out); err != nil {
		return 0, err
	}
	return len(rows), nil
}

func fullBackupPath(dictPath string) string {
	if strings.HasSuffix(dictPath, ".json") {
		return strings.TrimSuffix(dictPath, ".json") + ".full.json"
	}
	return dictPath + ".full"
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	ff := fileFormat{Version: 1, Queries: s.queries, Tags: s.tags}
	data, err := json.MarshalIndent(ff, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal tag learning: %w", err)
	}
	data = append(data, '\n')
	return writeFileAtomic(s.path, data)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tag-learn-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close temp file: %w", err)
	}
	_ = os.Chmod(tmpName, 0o644)
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("replace file: %w", err)
	}
	return nil
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
