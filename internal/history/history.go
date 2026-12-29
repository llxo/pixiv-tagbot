package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"pixiv-tagbot/internal/model"
)

type fileFormat struct {
	Version int                  `json:"version"`
	History map[string]time.Time `json:"history"`
}

// Store tracks the last sent time of each artwork ID and persists it as JSON.
// It is safe for concurrent use by manual commands and cron jobs.
type Store struct {
	mu      sync.Mutex
	path    string
	entries map[string]time.Time
}

// Load reads the history file. A missing file yields an empty store.
func Load(path string) (*Store, error) {
	s := &Store{path: path, entries: make(map[string]time.Time)}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("read history file: %w", err)
	}
	if len(data) == 0 {
		return s, nil
	}
	var ff fileFormat
	if err := json.Unmarshal(data, &ff); err != nil {
		return nil, fmt.Errorf("parse history file: %w", err)
	}
	if ff.History != nil {
		s.entries = ff.History
	}
	return s, nil
}

// Path returns the backing file path.
func (s *Store) Path() string { return s.path }

// LastSent returns the last sent time for an artwork ID.
func (s *Store) LastSent(id int) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.entries[strconv.Itoa(id)]
	return t, ok
}

// IsRecent reports whether the artwork was sent within the dedupe window.
// days <= 0 disables deduplication.
func (s *Store) IsRecent(id int, now time.Time, days int) bool {
	if days <= 0 {
		return false
	}
	t, ok := s.LastSent(id)
	if !ok {
		return false
	}
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	return !t.Before(cutoff)
}

// SplitRecent partitions works into eligible (not sent within window) and
// recent (sent within window). recent is sorted by last sent time ascending,
// so the oldest-sent items come first. days <= 0 puts everything in eligible.
func (s *Store) SplitRecent(works []model.Artwork, now time.Time, days int) (eligible, recent []model.Artwork) {
	if days <= 0 {
		return append([]model.Artwork(nil), works...), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	type recentItem struct {
		work model.Artwork
		sent time.Time
	}
	var recentList []recentItem
	for _, w := range works {
		t, ok := s.entries[strconv.Itoa(w.ID)]
		if ok && !t.Before(cutoff) {
			recentList = append(recentList, recentItem{work: w, sent: t})
		} else {
			eligible = append(eligible, w)
		}
	}
	sort.SliceStable(recentList, func(i, j int) bool {
		return recentList[i].sent.Before(recentList[j].sent)
	})
	for _, item := range recentList {
		recent = append(recent, item.work)
	}
	return eligible, recent
}

// RecordSent stores the given artwork IDs with sentAt and persists the file.
func (s *Store) RecordSent(ids []int, sentAt time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		s.entries[strconv.Itoa(id)] = sentAt
	}
	return s.saveLocked()
}

// Prune removes entries older than days. days <= 0 keeps everything.
func (s *Store) Prune(now time.Time, days int) (removed int) {
	if days <= 0 {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	for k, t := range s.entries {
		if t.Before(cutoff) {
			delete(s.entries, k)
			removed++
		}
	}
	return removed
}

// Save persists the current history atomically (temp file + rename).
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create history directory: %w", err)
	}
	ff := fileFormat{Version: 1, History: s.entries}
	data, err := json.MarshalIndent(ff, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal history: %w", err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".tagbot-history-*.tmp")
	if err != nil {
		return fmt.Errorf("create history temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("write history temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close history temp file: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("replace history file: %w", err)
	}
	return nil
}
