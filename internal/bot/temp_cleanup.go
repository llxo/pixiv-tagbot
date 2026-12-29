package bot

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

const previewTempTTL = 10 * time.Minute

// scheduleTempCleanup removes dir after delay unless it was cancelled/cleaned
// earlier by shutdown or tests.
func (s *Service) scheduleTempCleanup(dir string, delay time.Duration) {
	if dir == "" {
		return
	}
	s.tempMu.Lock()
	if s.tempCleanups == nil {
		s.tempCleanups = make(map[string]*time.Timer)
	}
	if old := s.tempCleanups[dir]; old != nil {
		old.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		s.tempMu.Lock()
		if cur := s.tempCleanups[dir]; cur == timer {
			delete(s.tempCleanups, dir)
			s.tempMu.Unlock()
			_ = os.RemoveAll(dir)
			return
		}
		s.tempMu.Unlock()
	})
	s.tempCleanups[dir] = timer
	s.tempMu.Unlock()
}

// CleanupPendingTemps stops pending cleanup timers and removes their dirs.
func (s *Service) CleanupPendingTemps() {
	s.tempMu.Lock()
	timers := s.tempCleanups
	s.tempCleanups = make(map[string]*time.Timer)
	s.tempMu.Unlock()
	for dir, timer := range timers {
		if timer != nil {
			timer.Stop()
		}
		_ = os.RemoveAll(dir)
	}
}

func movePreviewPages(pages []downloadedPage, want int, destDir string) ([]downloadedPage, bool) {
	if len(pages) == 0 || want <= 0 || len(pages) != want {
		return nil, false
	}
	for _, pg := range pages {
		if strings.TrimSpace(pg.path) == "" {
			return nil, false
		}
		info, err := os.Stat(pg.path)
		if err != nil || info.IsDir() {
			return nil, false
		}
	}
	out := make([]downloadedPage, 0, len(pages))
	for _, pg := range pages {
		dest := filepath.Join(destDir, filepath.Base(pg.path))
		if err := os.Rename(pg.path, dest); err != nil {
			return nil, false
		}
		out = append(out, downloadedPage{path: dest, fileName: pg.fileName})
	}
	return out, true
}
