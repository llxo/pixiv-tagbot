package bot

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"time"
)

const presetWatchInterval = 3 * time.Second

// StartPresetWatcher polls the presets JSON and hot reloads it when changed.
func (s *Service) StartPresetWatcher() {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	if s.watchStop != nil {
		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	s.watchStop = stop
	s.watchDone = done
	go func() {
		defer close(done)
		last := presetFingerprint(s.presetsPath)
		ticker := time.NewTicker(presetWatchInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				last = s.presetsChanged(last)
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
