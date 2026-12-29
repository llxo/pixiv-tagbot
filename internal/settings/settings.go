package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"pixiv-tagbot/internal/filter"
	"pixiv-tagbot/internal/l10n"
)

const (
	SendPhoto    = "photo"
	SendDocument = "document"
	SendBoth     = "both"
)

// Settings is the persistent global state that controls HOW images are sent.
// Tags/authors describe WHAT to search and live in per-query/preset data.
type Settings struct {
	Send         string   `json:"send"`
	Num          int      `json:"num"`
	NSFW         string   `json:"nsfw"`
	ExcludeAI    bool     `json:"exclude_ai"`
	MinBookmarks int      `json:"min_bookmarks"`
	Limit        int      `json:"limit"`
	Weight       string   `json:"weight"`
	ExcludeTags  []string `json:"exclude_tags"`
	ExcludeTypes []string `json:"exclude_types"`
	Language     string   `json:"language"`
}

// Default returns the initial persistent settings.
func Default() Settings {
	return Settings{
		Send:         SendPhoto,
		Num:          1,
		NSFW:         filter.NSFWOff,
		ExcludeAI:    true,
		MinBookmarks: 500,
		Limit:        3,
		Weight:       "bookmarks",
		ExcludeTags:  []string{},
		ExcludeTypes: []string{"manga"},
		Language:     string(l10n.DefaultLang),
	}
}

func normalize(s *Settings) {
	s.Send = strings.ToLower(strings.TrimSpace(s.Send))
	s.NSFW = strings.ToLower(strings.TrimSpace(s.NSFW))
	s.Weight = strings.ToLower(strings.TrimSpace(s.Weight))
	out := make([]string, 0, len(s.ExcludeTags))
	seen := make(map[string]struct{}, len(s.ExcludeTags))
	for _, raw := range s.ExcludeTags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		key := filter.NormalizeTag(tag)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, tag)
	}
	s.ExcludeTags = out
	typeOut := make([]string, 0, len(s.ExcludeTypes))
	typeSeen := make(map[string]struct{}, len(s.ExcludeTypes))
	for _, raw := range s.ExcludeTypes {
		typ := strings.ToLower(strings.TrimSpace(raw))
		if typ == "" {
			continue
		}
		if _, ok := typeSeen[typ]; ok {
			continue
		}
		typeSeen[typ] = struct{}{}
		typeOut = append(typeOut, typ)
	}
	s.ExcludeTypes = typeOut
	s.Language = strings.ToLower(strings.TrimSpace(s.Language))
	if s.Language == "" {
		s.Language = string(l10n.DefaultLang)
	} else if lang, ok := l10n.Parse(s.Language); ok {
		s.Language = string(lang)
	}
}

// Validate checks all persistent setting fields.
func Validate(s Settings) error {
	switch s.Send {
	case SendPhoto, SendDocument, SendBoth:
	default:
		return fmt.Errorf("send must be photo, document or both, got %q", s.Send)
	}
	if s.Num < 1 {
		return errors.New("num must be >= 1")
	}
	switch s.NSFW {
	case filter.NSFWOff, filter.NSFWR18, filter.NSFWAll:
	default:
		return fmt.Errorf("nsfw must be off, r18 or all, got %q", s.NSFW)
	}
	if s.MinBookmarks < 0 {
		return errors.New("min_bookmarks must be >= 0")
	}
	if s.Limit < 0 {
		return errors.New("limit must be >= 0")
	}
	switch s.Weight {
	case "bookmarks", "views", "uniform":
	default:
		return fmt.Errorf("weight must be bookmarks, views or uniform, got %q", s.Weight)
	}
	for _, typ := range s.ExcludeTypes {
		switch typ {
		case "illust", "manga", "ugoira":
		default:
			return fmt.Errorf("exclude_types must contain only illust, manga or ugoira, got %q", typ)
		}
	}
	if !l10n.Valid(s.Language) {
		return fmt.Errorf("language must be zh, ja or en, got %q", s.Language)
	}
	return nil
}

// Store holds settings in memory and persists every update atomically.
type Store struct {
	mu   sync.Mutex
	path string
	st   Settings
}

// Load reads the settings file. A missing file yields defaults.
func Load(path string) (*Store, error) {
	st := Default()
	if strings.TrimSpace(path) != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("read settings file: %w", err)
			}
		} else if len(strings.TrimSpace(string(data))) > 0 {
			if err := json.Unmarshal(data, &st); err != nil {
				return nil, fmt.Errorf("parse settings file: %w", err)
			}
		}
	}
	normalize(&st)
	if err := Validate(st); err != nil {
		return nil, fmt.Errorf("invalid settings file: %w", err)
	}
	return &Store{path: path, st: st}, nil
}

// Path returns the backing file path.
func (s *Store) Path() string { return s.path }

func (s *Store) snapshotLocked() Settings {
	cp := s.st
	cp.ExcludeTags = append([]string(nil), s.st.ExcludeTags...)
	cp.ExcludeTypes = append([]string(nil), s.st.ExcludeTypes...)
	return cp
}

// Get returns a copy of the current settings.
func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

// Update applies fn to a copy, validates, persists, then commits in memory.
func (s *Store) Update(fn func(*Settings) error) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.snapshotLocked()
	if err := fn(&next); err != nil {
		return s.snapshotLocked(), err
	}
	normalize(&next)
	if err := Validate(next); err != nil {
		return s.snapshotLocked(), err
	}
	if err := s.persistLocked(next); err != nil {
		return s.snapshotLocked(), err
	}
	s.st = next
	return s.snapshotLocked(), nil
}

func (s *Store) persistLocked(st Settings) error {
	if strings.TrimSpace(s.path) == "" {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create settings directory: %w", err)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal settings: %w", err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".tagbot-settings-*.tmp")
	if err != nil {
		return fmt.Errorf("create settings temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("write settings temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close settings temp file: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("replace settings file: %w", err)
	}
	return nil
}
