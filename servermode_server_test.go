//go:build server

package main

import (
	"errors"
	"testing"

	"moraina/internal/settings"
)

// TestServerModeOff checks that a server build updates nothing, takes no
// single instance lock and changes no system integration: each is refused
// before it does anything (go test -tags server).
func TestServerModeOff(t *testing.T) {
	t.Setenv("MORAINA_CONFIG_DIR", t.TempDir())
	prefs, _ := settings.Open("")
	s := newIntegrationService(prefs, launchArgs{active: -1})
	if updatesDisabled("o/r", "2026.11.0", nil) == "" {
		t.Error("a server build looks for updates")
	}
	if s.singleInstance() != nil {
		t.Error("a server build takes the single instance lock")
	}
	before := s.Status()
	st, autostartErr := s.SetAutostart(true)
	if st.Autostart.Installed != before.Autostart.Installed {
		t.Error("SetAutostart changed the autostart status in a server build")
	}
	st, menuErr := s.SetContextMenu(true)
	if st.ContextMenu.Installed != before.ContextMenu.Installed {
		t.Error("SetContextMenu changed the context menu status in a server build")
	}
	for name, err := range map[string]error{
		"SetAutostart":     autostartErr,
		"SetContextMenu":   menuErr,
		"relaunchElevated": (&DiskService{prefs: prefs}).relaunchElevated(nil),
		"notify":           (&notifier{}).send("id", "title", "body", ""),
	} {
		if !errors.Is(err, errServerMode) {
			t.Errorf("%s in a server build: %v, want errServerMode", name, err)
		}
	}
}
