package bot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pixiv-tagbot/internal/config"
)

// LoadLastQuery loads persisted last queries from path and remembers path for
// subsequent saves. A missing file is treated as an empty state.
func (s *Service) LoadLastQuery(path string) error {
	path = strings.TrimSpace(path)
	s.lastMu.Lock()
	s.lastQueryPath = path
	s.lastMu.Unlock()
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("read last query file: %w", err)
		}
	} else if len(bytes.TrimSpace(data)) > 0 {
		var queries map[int64]config.ResolvedPreset
		if err := json.Unmarshal(data, &queries); err != nil {
			return fmt.Errorf("parse last query file: %w", err)
		}
		if len(queries) > 0 {
			s.lastMu.Lock()
			if s.lastQuery == nil {
				s.lastQuery = make(map[int64]config.ResolvedPreset)
			}
			for id, q := range queries {
				s.lastQuery[id] = q
			}
			s.lastMu.Unlock()
		}
	}
	feedbackPath := filepath.Join(filepath.Dir(path), "tagbot_feedback_queries.json")
	if err := s.loadFeedbackQueries(feedbackPath); err != nil {
		return err
	}
	s.lastMu.Lock()
	s.feedbackQueryPath = feedbackPath
	s.lastMu.Unlock()
	return nil
}

func (s *Service) loadFeedbackQueries(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read feedback query file: %w", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	var queries map[string]config.ResolvedPreset
	if err := json.Unmarshal(data, &queries); err != nil {
		return fmt.Errorf("parse feedback query file: %w", err)
	}
	if len(queries) == 0 {
		return nil
	}
	s.lastMu.Lock()
	if s.feedbackQueries == nil {
		s.feedbackQueries = make(map[string]config.ResolvedPreset)
	}
	for id, q := range queries {
		s.feedbackQueries[id] = q
	}
	s.lastMu.Unlock()
	return nil
}

func feedbackQueryKey(chatID, msgID int64) string {
	return fmt.Sprintf("%d:%d", chatID, msgID)
}

func (s *Service) setFeedbackQuery(chatID, msgID int64, r config.ResolvedPreset) {
	if msgID <= 0 {
		return
	}
	key := feedbackQueryKey(chatID, msgID)
	cp := cloneResolvedPreset(r)
	s.lastMu.Lock()
	if s.feedbackQueries == nil {
		s.feedbackQueries = make(map[string]config.ResolvedPreset)
	}
	s.feedbackQueries[key] = cp
	path := s.feedbackQueryPath
	snapshot := make(map[string]config.ResolvedPreset, len(s.feedbackQueries))
	for id, q := range s.feedbackQueries {
		snapshot[id] = q
	}
	s.lastMu.Unlock()
	if path != "" {
		if err := writeFeedbackQueries(path, snapshot); err != nil {
			s.log.Error("failed to save feedback queries", "path", path, "err", err)
		}
	}
}

func (s *Service) getFeedbackQuery(chatID, msgID int64) (config.ResolvedPreset, bool) {
	if msgID <= 0 {
		return config.ResolvedPreset{}, false
	}
	s.lastMu.Lock()
	defer s.lastMu.Unlock()
	r, ok := s.feedbackQueries[feedbackQueryKey(chatID, msgID)]
	return r, ok
}

func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal query: %w", err)
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create query directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".last-query-*.tmp")
	if err != nil {
		return fmt.Errorf("create query temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("write query temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close query temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("replace query file: %w", err)
	}
	return nil
}

func writeLastQueries(path string, queries map[int64]config.ResolvedPreset) error {
	return writeJSONAtomic(path, queries)
}

func writeFeedbackQueries(path string, queries map[string]config.ResolvedPreset) error {
	return writeJSONAtomic(path, queries)
}
