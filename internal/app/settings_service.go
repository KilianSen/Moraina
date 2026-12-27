package app

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/fileops"
	"moraina/internal/patterns"
	"moraina/internal/scan"
	"moraina/internal/settings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// EventSettings is emitted with the new settings whenever they change.
const EventSettings = "settings:changed"

// userRulesFile is the name of the user's own cleanup rules in the config
// folder.
const userRulesFile = "cleanup-rules.json"

// openSettings opens the settings store at its usual place. Problems are
// logged: Moraina then runs with the defaults. A server build reads the
// file but keeps its settings in memory: it writes nothing to the config
// folder of whoever runs it.
func openSettings() *settings.Store {
	path, err := settings.DefaultPath()
	if err != nil {
		log.Printf("settings: no config folder, settings are not saved: %v", err)
	}
	store, err := settings.Open(path)
	if err != nil {
		log.Printf("settings: %v; using the defaults", err)
	}
	if serverMode {
		return inMemory(store)
	}
	return store
}

// inMemory returns a store holding the settings of store in memory only.
func inMemory(store *settings.Store) *settings.Store {
	mem, _ := settings.Open("")
	v := store.Get()
	_, _ = mem.Update(func(cur *settings.Settings) { *cur = v })
	return mem
}

// store returns the settings store; a service made without one gets an
// in-memory store with the defaults.
func (s *DiskService) store() *settings.Store {
	s.prefsOnce.Do(func() {
		if s.prefs == nil {
			s.prefs, _ = settings.Open("")
		}
	})
	return s.prefs
}

// GetSettings returns the current settings.
func (s *DiskService) GetSettings() settings.Settings {
	return s.store().Get()
}

// SetSettings changes the settings and returns them as stored: normalized,
// with invalid entries dropped (scan.lastPath is kept as the app set it).
// They apply at once; scan settings apply to the next scan.
func (s *DiskService) SetSettings(v settings.Settings) (settings.Settings, error) {
	out, err := s.store().Set(v)
	s.settingsChanged()
	return out, err
}

// ResetSettings restores the default settings.
func (s *DiskService) ResetSettings() (settings.Settings, error) {
	out, err := s.store().Reset()
	s.settingsChanged()
	return out, err
}

// settingsChanged applies what takes effect at once and tells the frontend.
// Calls are serialized and each applies the settings as stored when it
// runs, so that two changes at once cannot be applied in the wrong order
// (the older last).
func (s *DiskService) settingsChanged() {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	v := s.store().Get()
	for _, t := range s.allScans() {
		t.sc.Tree.SetShowHidden(v.Display.ShowHidden)
	}
	s.applyLive(v)
	s.saveSession()
	if app := application.Get(); app != nil {
		app.Event.Emit(EventSettings, v)
	}
}

// initialScanPath is the folder to scan at startup: the command line's,
// else the last one scanned if the settings say to reopen it and it is
// still there. A saved scan given on the command line (openPath) wins over
// both in the frontend, and keeps the last folder from being reopened.
func (s *DiskService) initialScanPath() string {
	if s.startPath != "" {
		return s.startPath
	}
	if s.openPath != "" {
		return ""
	}
	v := s.store().Get()
	if !v.Scan.ReopenLast || v.Scan.LastPath == "" {
		return ""
	}
	if fi, err := os.Stat(v.Scan.LastPath); err != nil || !fi.IsDir() {
		return ""
	}
	return v.Scan.LastPath
}

// scanOptions returns the options for a new scan from the settings.
func (s *DiskService) scanOptions() scan.Options {
	v := s.store().Get().Scan
	return scan.Options{
		Workers:       v.Workers,
		OneFileSystem: !v.CrossFilesystems,
		Exclude:       scan.NewExcluder(v.Exclude),
		FollowLinks:   v.FollowLinks,
		ReadCloud:     !v.SkipCloud,
		Rules:         s.ruleSet(true).Matcher,
	}
}

// scanStarted applies the settings to a scan that just started and
// remembers its folder.
func (s *DiskService) scanStarted(sc *scan.Scan) {
	sc.Tree.SetShowHidden(s.store().Get().Display.ShowHidden)
	root := sc.Tree.RootPath
	if _, err := s.store().Update(func(v *settings.Settings) { v.Scan.LastPath = root }); err != nil {
		log.Printf("settings: %v", err)
	}
}

// cleanupOptions returns the staleness threshold and the ignored matches
// of the settings, resolved to node IDs of sc.
func (s *DiskService) cleanupOptions(sc *scan.Scan) scan.CleanupOptions {
	v := s.store().Get().Cleanup
	opts := scan.CleanupOptions{StaleAfter: time.Duration(v.StaleMonths) * 30 * 24 * time.Hour}
	for _, p := range v.Ignored {
		if id, ok := sc.Tree.Lookup(p); ok {
			if opts.Skip == nil {
				opts.Skip = map[uint32]bool{}
			}
			opts.Skip[id] = true
		}
	}
	return opts
}

// checkProtected refuses to move a protected path, or one that holds a
// protected path, to the trash.
func (s *DiskService) checkProtected(path string) error {
	return fileops.CheckProtected(path, s.store().Get().FileActions.Protected)
}

// RulesInfo describes the cleanup rules for the settings page.
type RulesInfo struct {
	// Rules lists every rule, built-in and the user's, disabled ones too.
	Rules []patterns.Rule `json:"rules"`
	// Path is the user's rules file.
	Path string `json:"path"`
	// UserRules is how many of the user's rules are valid.
	UserRules int `json:"userRules"`
	// Errors says what is wrong in the user's rules file.
	Errors []string `json:"errors"`
}

// CleanupRules lists all cleanup rules and reports on the user's rules file.
func (s *DiskService) CleanupRules() RulesInfo {
	set := s.ruleSet(false)
	path, _ := configdir.File(userRulesFile)
	errs := set.Errors
	if errs == nil {
		errs = []string{}
	}
	return RulesInfo{Rules: set.Matcher.Rules(), Path: path, UserRules: set.UserRules, Errors: errs}
}

// OpenRulesFile opens the user's rules file in the default editor,
// creating it with a commented example first if it does not exist.
func (s *DiskService) OpenRulesFile() error {
	if serverMode {
		return errServerMode
	}
	path, err := configdir.File(userRulesFile)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		if err := settings.WriteAtomic(path, []byte(patterns.ExampleUserRules)); err != nil {
			return fmt.Errorf("could not create %s: %w", path, err)
		}
	}
	if err := fileops.Open(path); err != nil {
		// No application for .json files: show it in the file manager.
		return errors.Join(err, fileops.Reveal(path))
	}
	return nil
}

// SetWindowDark gives the native window parts (the Mica backdrop, the
// window menu) the frontend's resolved theme.
func (s *DiskService) SetWindowDark(dark bool) {
	if hwnd := ownerWindow(); hwnd != 0 {
		application.InvokeAsync(func() { setNativeDark(hwnd, dark) })
	}
}

// ruleCache keeps the compiled rules until the user's file or the
// disabled rules change.
type ruleCache struct {
	mu      sync.Mutex
	key     [2]string // [0] for the set without disabled rules, [1] with
	sets    [2]patterns.RuleSet
	present [2]bool
}

// ruleSet compiles the built-in rules with the user's, leaving out the
// disabled ones if withoutDisabled.
func (s *DiskService) ruleSet(withoutDisabled bool) patterns.RuleSet {
	var disabled []string
	slot := 0
	if withoutDisabled {
		disabled = s.store().Get().Cleanup.DisabledRules
		slot = 1
	}
	path, _ := configdir.File(userRulesFile)
	stamp := ""
	fi, statErr := os.Stat(path)
	if statErr == nil && path != "" {
		stamp = fmt.Sprintf("%d/%d", fi.Size(), fi.ModTime().UnixNano())
	}
	key := stamp + "|" + strings.Join(slices.Sorted(slices.Values(disabled)), ",")

	c := &s.rules
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.present[slot] && c.key[slot] == key {
		return c.sets[slot]
	}
	var data []byte
	if stamp != "" {
		var err error
		data, err = os.ReadFile(path) //nolint:gosec // the user's own rules file in the config folder
		if err != nil {
			log.Printf("cleanup rules: %v", err)
		}
	}
	set := patterns.CompileSet(data, disabled, patterns.HostEnv())
	c.key[slot], c.sets[slot], c.present[slot] = key, set, true
	return set
}
