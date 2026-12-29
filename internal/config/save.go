package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// readPresetsRaw loads the presets JSON file into raw top-level and presets maps.
// A missing file yields empty maps.
func readPresetsRaw(path string) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, nil, fmt.Errorf("read presets file: %w", err)
		}
		data = []byte("{}")
	}
	root := make(map[string]json.RawMessage)
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &root); err != nil {
			return nil, nil, fmt.Errorf("parse presets JSON: %w", err)
		}
	}
	if root == nil {
		root = make(map[string]json.RawMessage)
	}
	rawPresets := make(map[string]json.RawMessage)
	if raw, ok := root["presets"]; ok && len(bytes.TrimSpace(raw)) > 0 && string(bytes.TrimSpace(raw)) != "null" {
		if err := json.Unmarshal(raw, &rawPresets); err != nil {
			return nil, nil, fmt.Errorf("parse presets: %w", err)
		}
	}
	if rawPresets == nil {
		rawPresets = make(map[string]json.RawMessage)
	}
	return root, rawPresets, nil
}

// writePresetsRaw validates the root document and atomically replaces path.
func writePresetsRaw(path string, root map[string]json.RawMessage) error {
	candidate, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal presets file: %w", err)
	}
	candidate = append(candidate, '\n')
	if _, err := ParsePresets(candidate); err != nil {
		return fmt.Errorf("generated presets config is invalid: %w", err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create presets directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".presets-*.tmp")
	if err != nil {
		return fmt.Errorf("create presets temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(candidate); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("write presets temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close presets temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("replace presets file: %w", err)
	}
	return nil
}

// SavePreset writes (or overwrites) a named preset in the presets JSON file.
// Other top-level fields and presets are preserved, as are schedule, target_chat_id
// and description of an existing preset being overwritten. Caption is only
// persisted when it differs from globalCaption.
func SavePreset(path, name string, r ResolvedPreset, globalCaption string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("presets file path is empty")
	}
	name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if name == "" || strings.ContainsAny(name, " \t\r\n@") {
		return fmt.Errorf("invalid preset name %q: must not be empty or contain whitespace or @", name)
	}

	root, rawPresets, err := readPresetsRaw(path)
	if err != nil {
		return err
	}

	var existing Preset
	if raw, ok := rawPresets[name]; ok {
		if err := json.Unmarshal(raw, &existing); err != nil {
			return fmt.Errorf("parse existing preset %q: %w", name, err)
		}
	}

	strPtr := func(v string) *string { return &v }

	// Presets store query content only (tags/authors/excludes and optional
	// caption); sending format/count/rating/threshold are global settings state.
	p := Preset{
		Description:   existing.Description,
		Tags:          append([]string(nil), r.Tags...),
		Authors:       append([]int(nil), r.Authors...),
		ExcludeTags:   append([]string(nil), r.ExcludeTags...),
		Schedule:      existing.Schedule,
		ScheduleStart: existing.ScheduleStart,
		TargetChatID:  existing.TargetChatID,
	}
	if r.Caption != "" && r.Caption != globalCaption {
		p.Caption = strPtr(r.Caption)
	}

	rawPreset, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal preset: %w", err)
	}
	rawPresets[name] = rawPreset
	rawPresetsBytes, err := json.Marshal(rawPresets)
	if err != nil {
		return fmt.Errorf("marshal presets: %w", err)
	}
	root["presets"] = rawPresetsBytes
	return writePresetsRaw(path, root)
}

// DeletePreset removes a named preset from the presets JSON file while
// preserving all other top-level fields and presets.
func DeletePreset(path, name string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("presets file path is empty")
	}
	name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if name == "" || strings.ContainsAny(name, " \t\r\n@") {
		return fmt.Errorf("invalid preset name %q: must not be empty or contain whitespace or @", name)
	}

	root, rawPresets, err := readPresetsRaw(path)
	if err != nil {
		return err
	}
	if _, ok := rawPresets[name]; !ok {
		return fmt.Errorf("preset @%s not found", name)
	}
	delete(rawPresets, name)
	rawPresetsBytes, err := json.Marshal(rawPresets)
	if err != nil {
		return fmt.Errorf("marshal presets: %w", err)
	}
	root["presets"] = rawPresetsBytes
	return writePresetsRaw(path, root)
}

// RenamePreset renames a preset key in place, preserving its fields and all
// other top-level fields and presets.
func RenamePreset(path, oldName, newName string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("presets file path is empty")
	}
	oldName = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(oldName), "@"))
	newName = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(newName), "@"))
	if oldName == "" || strings.ContainsAny(oldName, " \t\r\n@") {
		return fmt.Errorf("invalid preset name %q: must not be empty or contain whitespace or @", oldName)
	}
	if newName == "" || strings.ContainsAny(newName, " \t\r\n@") {
		return fmt.Errorf("invalid preset name %q: must not be empty or contain whitespace or @", newName)
	}
	if oldName == newName {
		return nil
	}

	root, rawPresets, err := readPresetsRaw(path)
	if err != nil {
		return err
	}
	raw, ok := rawPresets[oldName]
	if !ok {
		return fmt.Errorf("preset @%s not found", oldName)
	}
	if _, exists := rawPresets[newName]; exists {
		return fmt.Errorf("preset @%s already exists", newName)
	}
	delete(rawPresets, oldName)
	rawPresets[newName] = raw
	rawPresetsBytes, err := json.Marshal(rawPresets)
	if err != nil {
		return fmt.Errorf("marshal presets: %w", err)
	}
	root["presets"] = rawPresetsBytes
	return writePresetsRaw(path, root)
}

// UpdatePresetSchedule sets (or clears, when schedule is empty) the interval
// schedule of an existing preset, preserving its other fields. start is the
// time the schedule was configured; subsequent runs are anchored to it.
func UpdatePresetSchedule(path, name, schedule string, start time.Time) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("presets file path is empty")
	}
	name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if name == "" || strings.ContainsAny(name, " \t\r\n@") {
		return fmt.Errorf("invalid preset name %q: must not be empty or contain whitespace or @", name)
	}

	root, rawPresets, err := readPresetsRaw(path)
	if err != nil {
		return err
	}
	raw, ok := rawPresets[name]
	if !ok {
		return fmt.Errorf("preset @%s not found", name)
	}
	var p Preset
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("parse preset %q: %w", name, err)
	}
	p.Schedule = strings.TrimSpace(schedule)
	if p.Schedule == "" {
		p.ScheduleStart = ""
	} else if !start.IsZero() {
		p.ScheduleStart = start.UTC().Format(time.RFC3339)
	}
	rawPreset, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal preset: %w", err)
	}
	rawPresets[name] = rawPreset
	rawPresetsBytes, err := json.Marshal(rawPresets)
	if err != nil {
		return fmt.Errorf("marshal presets: %w", err)
	}
	root["presets"] = rawPresetsBytes
	return writePresetsRaw(path, root)
}
