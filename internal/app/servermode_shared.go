package app

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/settings"
)

// errServerMode refuses what a server build (servermode.go) does not do.
var errServerMode = errors.New("not available in server mode")

// appNow is the time ages and the like are worked out against: time.Now,
// except in a server build started with MORAINA_FAKE_NOW (servermode.go).
var appNow = time.Now

// useServerConfig gives a server build a config folder that is not its
// runner's: everything Moraina keeps there (settings, session, autosaves
// and their seal key, recent scans, the duplicates cache, disk and drive
// health history, the log) then goes to a folder nobody uses, however it
// is written, today or later. With $MORAINA_CONFIG_DIR set that folder is
// used as it is: whoever set it owns it (tools/screenshots seeds it with
// settings and a baseline scan sealed with its key). Otherwise it is a new
// temporary folder, deleted by the returned function when Moraina quits,
// that starts with a copy of the runner's settings file (read, never
// written), so that the build looks as the runner's app does. The desktop
// app keeps its folder (the function does nothing).
func useServerConfig() (remove func()) {
	if !serverMode || os.Getenv(configdir.EnvOverride) != "" {
		return func() {}
	}
	userDir, _ := configdir.Dir()
	dir, err := newServerConfig(userDir)
	if err != nil {
		// Never fall back to the runner's folder.
		log.Fatalf("server build: no config folder of its own: %v", err)
	}
	_ = os.Setenv(configdir.EnvOverride, dir)
	return func() { _ = os.RemoveAll(dir) }
}

// newServerConfig makes a temporary config folder holding a copy of the
// settings file in userDir, the runner's folder (if there is one; userDir may be "").
func newServerConfig(userDir string) (string, error) {
	dir, err := os.MkdirTemp("", "Moraina-server-")
	if err != nil {
		return "", err
	}
	if userDir == "" {
		return dir, nil
	}
	data, err := os.ReadFile(filepath.Join(userDir, settings.FileName)) //nolint:gosec // G304: the settings file in the config folder
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("server build: settings not read, using the defaults: %v", err)
		}
		return dir, nil
	}
	//nolint:gosec // G703: our own new temporary folder
	if err := os.WriteFile(filepath.Join(dir, settings.FileName), data, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("settings: %w", err)
	}
	return dir, nil
}
