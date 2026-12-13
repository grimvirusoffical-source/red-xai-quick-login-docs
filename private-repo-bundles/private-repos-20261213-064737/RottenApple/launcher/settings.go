package launcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"unicode/utf8"

	"rottenapple/rarxai"
)

// Fixed settings (SPEC §10.4): every app gets these and a developer cannot remove, rename or shadow them.
// Their ids start with "launcher." and the manifest schema may not use that prefix.
var FixedSettings = []rarxai.Setting{
	{ID: "launcher.appearance", Type: "select", Label: "Appearance", Options: []string{"dark", "system", "light"}, Default: "dark"},
	{ID: "launcher.reduceMotion", Type: "toggle", Label: "Reduce motion", Default: "false"},
	{ID: "launcher.largeText", Type: "toggle", Label: "Large text", Default: "false"},
	{ID: "launcher.analytics", Type: "toggle", Label: "Share usage statistics with this app's developer", Default: "false"},
	{ID: "launcher.crashReports", Type: "toggle", Label: "Send crash reports", Default: "false"},
	{ID: "launcher.notifications", Type: "toggle", Label: "Allow notifications from this app", Default: "false"},
	{ID: "launcher.skipSplash", Type: "toggle", Label: "Shorten the splash screen", Default: "false"},
	{ID: "launcher.autoUpdate", Type: "toggle", Label: "Update automatically", Default: "true"},
	{ID: "launcher.style", Type: "select", Label: "Style", Options: []string{"poison", "core", "rot", "bruise", "spore"}, Default: "poison"},
}

const fixedPrefix = "launcher."

var (
	ErrNoSuchSetting = errors.New("no such setting")
	ErrBadValue      = errors.New("that value is not allowed for this setting")
	ErrStyleLocked   = errors.New("this app's developer has not allowed changing the style")
)

// SettingsStore keeps values per user and app as one JSON file each.
type SettingsStore struct {
	Dir  string
	mu   sync.Mutex
	subs map[string][]chan Change
}

// Change is the payload of settings.onChange.
type Change struct {
	App, ID, Value string
}

// Schema returns the fixed settings (with the style control present only when the developer allows the
// user to pick) followed by the developer's own. Developer ids that collide with the fixed prefix or each
// other are dropped.
func Schema(in *Installed) []rarxai.Setting {
	var out []rarxai.Setting
	for _, s := range FixedSettings {
		if s.ID == "launcher.style" {
			s.Default = in.Style
			if !in.StylePick {
				continue
			}
		}
		out = append(out, s)
	}
	seen := map[string]bool{}
	for _, s := range in.Settings {
		if len(s.ID) >= len(fixedPrefix) && s.ID[:len(fixedPrefix)] == fixedPrefix || seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	return out
}

func find(schema []rarxai.Setting, id string) *rarxai.Setting {
	for i := range schema {
		if schema[i].ID == id {
			return &schema[i]
		}
	}
	return nil
}

func validValue(s *rarxai.Setting, v string) error {
	switch s.Type {
	case "toggle":
		if v != "true" && v != "false" {
			return ErrBadValue
		}
	case "select":
		for _, o := range s.Options {
			if o == v {
				return nil
			}
		}
		return ErrBadValue
	case "slider": // Options = [min, max]
		if len(s.Options) != 2 {
			return ErrBadValue
		}
		lo, e1 := strconv.ParseFloat(s.Options[0], 64)
		hi, e2 := strconv.ParseFloat(s.Options[1], 64)
		x, e3 := strconv.ParseFloat(v, 64)
		if e1 != nil || e2 != nil || e3 != nil || x < lo || x > hi {
			return ErrBadValue
		}
	case "text":
		if utf8.RuneCountInString(v) > 500 || !utf8.ValidString(v) {
			return ErrBadValue
		}
	default: // button, section: nothing to store
		return fmt.Errorf("%w: %s is not a value control", ErrBadValue, s.Type)
	}
	return nil
}

func (s *SettingsStore) path(app string) string { return filepath.Join(s.Dir, app+".json") }

func (s *SettingsStore) load(app string) map[string]string {
	m := map[string]string{}
	if b, err := os.ReadFile(s.path(app)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// List returns every setting's current value (default when never set).
func (s *SettingsStore) List(in *Installed) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved := s.load(in.AppID)
	out := map[string]string{}
	for _, d := range Schema(in) {
		if d.Type == "button" || d.Type == "section" {
			continue
		}
		if v, ok := saved[d.ID]; ok && validValue(&d, v) == nil {
			out[d.ID] = v
		} else {
			out[d.ID] = d.Default
		}
	}
	return out
}

// Get returns one value.
func (s *SettingsStore) Get(in *Installed, id string) (string, error) {
	if d := find(Schema(in), id); d == nil {
		if id == "launcher.style" {
			return "", ErrStyleLocked
		}
		return "", ErrNoSuchSetting
	}
	return s.List(in)[id], nil
}

// Set validates against the schema and saves. The style control exists only when the developer allowed it.
func (s *SettingsStore) Set(in *Installed, id, value string) error {
	d := find(Schema(in), id)
	if d == nil {
		if id == "launcher.style" {
			return ErrStyleLocked
		}
		return ErrNoSuchSetting
	}
	if err := validValue(d, value); err != nil {
		return err
	}
	s.mu.Lock()
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		s.mu.Unlock()
		return err
	}
	m := s.load(in.AppID)
	m[id] = value
	b, _ := json.Marshal(m)
	err := writeFileAtomic(s.path(in.AppID), b, 0o600)
	subs := append([]chan Change(nil), s.subs[in.AppID]...)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	for _, ch := range subs {
		select {
		case ch <- Change{in.AppID, id, value}:
		default: // a slow listener does not block the setter
		}
	}
	return nil
}

// Subscribe returns a channel of changes for an app (settings.onChange) and a cancel function.
func (s *SettingsStore) Subscribe(app string) (<-chan Change, func()) {
	ch := make(chan Change, 16)
	s.mu.Lock()
	if s.subs == nil {
		s.subs = map[string][]chan Change{}
	}
	s.subs[app] = append(s.subs[app], ch)
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		l := s.subs[app]
		for i := range l {
			if l[i] == ch {
				s.subs[app] = append(l[:i:i], l[i+1:]...)
				break
			}
		}
	}
}

// EffectiveStyle is the style the launcher chrome uses for this app: the developer's default, or the
// user's pick if (and only if) the developer allowed picking.
func (s *SettingsStore) EffectiveStyle(in *Installed) string {
	if !in.StylePick {
		return in.Style
	}
	if v := s.List(in)["launcher.style"]; v != "" {
		return v
	}
	return in.Style
}
