package tui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/termclash/termclash/internal/fsutil"
)

// preferences is the small client-side settings file written by the TUI.
// Language is deliberately a client preference rather than daemon state:
// different operators connecting to the same daemon may prefer different
// languages.
type preferences struct {
	Favorites map[string]bool `json:"favorites,omitempty"`
	Schema    int             `json:"schema,omitempty"`
	Lang      string          `json:"lang,omitempty"`
}

type preferenceStore struct {
	path string
}

const preferenceFileName = "client.json"

// defaultPreferenceStore follows the user's XDG config directory (or
// TERMCLASH_CONFIG_DIR in tests/portable setups). When invoked through sudo it
// is normally /root/.config/termclash/client.json.
func defaultPreferenceStore() *preferenceStore {
	if dir := strings.TrimSpace(os.Getenv("TERMCLASH_CONFIG_DIR")); dir != "" {
		return &preferenceStore{path: filepath.Join(dir, preferenceFileName)}
	}
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return &preferenceStore{}
	}
	return &preferenceStore{path: filepath.Join(dir, "termclash", preferenceFileName)}
}

func (s *preferenceStore) pathOrEmpty() string {
	if s == nil {
		return ""
	}
	return s.path
}

// load returns the saved preferences. A missing, unreadable or corrupt file is
// treated as "no preference yet"; the next successful toggle rewrites it with
// a valid document. Language values are normalised, so hand-edited values such
// as "zh-CN" or "English" work too.
func (s *preferenceStore) load() preferences {
	if s == nil || s.path == "" {
		return preferences{}
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return preferences{}
	}
	var p preferences
	if err := json.Unmarshal(data, &p); err != nil {
		return preferences{}
	}
	p.Lang = normalizeLang(p.Lang)
	return p
}

// saveLanguage persists the preference atomically (temp file + fsync + rename)
// under the TUI user's config directory.
func (s *preferenceStore) saveLanguage(lang string) error {
	if s == nil || s.path == "" {
		return errors.New("cannot locate the user config directory")
	}
	lang = normalizeLang(lang)
	if lang == "" {
		return errors.New("unsupported language")
	}
	p := s.load()
	p.Schema = 1
	p.Lang = lang
	return s.save(p)
}
func (s *preferenceStore) save(p preferences) error {
	if s == nil || s.path == "" {
		return errors.New("cannot locate preferences")
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Keep our own private config directory inaccessible to other local users.
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsutil.WriteFileAtomic(s.path, data, 0o600)
}

// resolveStartupLang defines the persisted-language precedence:
//  1. explicit --lang (and the caller persists it);
//  2. previously saved preference;
//  3. TERMCLASH_LANG;
//  4. zh in the locale variables, otherwise English.
func resolveStartupLang(flagLang, savedLang, envLang, locale string) string {
	if l := normalizeLang(flagLang); l != "" {
		return l
	}
	if l := normalizeLang(savedLang); l != "" {
		return l
	}
	if l := normalizeLang(envLang); l != "" {
		return l
	}
	if strings.Contains(strings.ToLower(locale), "zh") {
		return "zh"
	}
	return "en"
}

func localeHint() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	return ""
}

// PreferencePath returns the user settings file included in offline backups.
func PreferencePath() string { return defaultPreferenceStore().pathOrEmpty() }
