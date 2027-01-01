package bot

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/fsnotify/fsnotify"
)

// StartPresetWatcher watches the presets directory and hot reloads the file
// when it changes. Watching the directory also catches atomic temp-file renames.
func (s *Service) StartPresetWatcher() {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	if s.watchStop != nil {
		return
	}
	path := strings.TrimSpace(s.presetsPath)
	if path == "" {
		return
	}
	dir := filepath.Dir(path)
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		s.log.Warn("failed to create preset watcher", "err", err)
		return
	}
	if err := watcher.Add(dir); err != nil {
		_ = watcher.Close()
		s.log.Warn("failed to watch presets directory", "dir", dir, "err", err)
		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	s.watchStop = stop
	s.watchDone = done
	go func() {
		defer close(done)
		defer watcher.Close()
		last := presetFingerprint(path)
		cleanPath := filepath.Clean(path)
		for {
			select {
			case <-stop:
				return
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if !strings.EqualFold(filepath.Clean(event.Name), cleanPath) {
					continue
				}
				if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) == 0 {
					continue
				}
				last = s.presetsChanged(last)
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				s.log.Warn("preset watcher error", "err", err)
			}
		}
	}()
}

// StopPresetWatcher stops the presets file watcher.
func (s *Service) StopPresetWatcher() {
	s.watchMu.Lock()
	stop := s.watchStop
	done := s.watchDone
	s.watchStop = nil
	s.watchDone = nil
	s.watchMu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
}

// presetsChanged checks the presets file for changes and reloads it once per
// distinct content. It returns the current fingerprint.
func (s *Service) presetsChanged(last string) string {
	cur := presetFingerprint(s.presetsPath)
	if cur == "" || cur == last {
		return last
	}
	if err := s.reloadPresetsFromDisk(); err != nil {
		s.log.Warn("failed to hot-reload presets; keeping previous config", "err", err)
	} else {
		s.log.Info("presets hot-reloaded", "presets", len(s.currentConfig().PresetList()))
	}
	return cur
}

func presetFingerprint(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
