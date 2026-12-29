package bot

import (
	"runtime/debug"
	"strings"

	"pixiv-tagbot/internal/config"
	"pixiv-tagbot/internal/l10n"
	"pixiv-tagbot/internal/tagdict"
	"pixiv-tagbot/internal/taglearn"
)

// SetTagDict attaches an optional Chinese-Japanese Pixiv tag dictionary.
func (s *Service) SetTagDict(d *tagdict.Dict) {
	s.tagDictMu.Lock()
	s.tagDict = d
	s.tagDictMu.Unlock()
}

// SetTagDictPath remembers the dictionary file for the rebuild command.
func (s *Service) SetTagDictPath(path string) {
	s.tagDictMu.Lock()
	s.tagDictPath = strings.TrimSpace(path)
	s.tagDictMu.Unlock()
}

func (s *Service) getTagDict() *tagdict.Dict {
	s.tagDictMu.RLock()
	defer s.tagDictMu.RUnlock()
	return s.tagDict
}

func (s *Service) tagDictFile() string {
	s.tagDictMu.RLock()
	defer s.tagDictMu.RUnlock()
	return s.tagDictPath
}

func (s *Service) tagDictEnabled() bool {
	return s.lang() == l10n.Zh
}

// ApplyTagDictLanguage loads the Chinese tag dictionary only for Chinese UI
// and releases it for other languages.
func (s *Service) ApplyTagDictLanguage() (int, bool, error) {
	if !s.tagDictEnabled() {
		if s.getTagDict() != nil {
			s.SetTagDict(nil)
			debug.FreeOSMemory()
		}
		return 0, false, nil
	}
	if d := s.getTagDict(); d != nil {
		return d.Len(), true, nil
	}
	path := s.tagDictFile()
	if path == "" {
		return 0, false, nil
	}
	dict, err := tagdict.Load(path)
	if err != nil {
		return 0, false, err
	}
	s.SetTagDict(dict)
	return dict.Len(), true, nil
}

// SetTagLearn attaches the optional tag learning store.
func (s *Service) SetTagLearn(store *taglearn.Store) {
	s.learn = store
}

// translateQueryTags maps Chinese tag aliases to Pixiv tags before searching
// and local filtering. Original tags and unknown words are left unchanged.
// Dictionary hits for positive query tags are recorded for learning.
func (s *Service) translateQueryTags(r config.ResolvedPreset) config.ResolvedPreset {
	if !s.tagDictEnabled() {
		return r
	}
	d := s.getTagDict()
	if d == nil {
		return r
	}
	out := r
	out.Tags = translateTagList(d, r.Tags)
	out.ExcludeTags = translateTagList(d, r.ExcludeTags)
	for _, tag := range r.Tags {
		ja, hit := d.Lookup(tag)
		if hit && s.learn != nil {
			if err := s.learn.RecordQuery(tag, ja, s.now()); err != nil {
				s.log.Error("failed to record tag query learning", "err", err)
			}
		}
	}
	return out
}

func translateTagList(d *tagdict.Dict, tags []string) []string {
	if len(tags) == 0 {
		return tags
	}
	out := make([]string, len(tags))
	for i, tag := range tags {
		out[i] = d.ToJapanese(tag)
	}
	return out
}
