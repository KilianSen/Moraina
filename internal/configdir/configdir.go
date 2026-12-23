// Package configdir locates the folder DiskVis keeps its files in: the
// window's place, the settings and the user's own cleanup rules.
package configdir

import (
	"os"
	"path/filepath"
)

// EnvOverride names an environment variable that, when set, replaces the
// config folder. Tests and test runs of the app use it so that they never
// touch the user's real settings.
const EnvOverride = "DISKVIS_CONFIG_DIR"

// Dir returns the config folder: $DISKVIS_CONFIG_DIR if set, otherwise
// DiskVis in the user's config directory (%APPDATA%\DiskVis on Windows,
// ~/Library/Application Support/DiskVis on macOS, ~/.config/DiskVis on
// Linux). It is not created.
func Dir() (string, error) {
	if d := os.Getenv(EnvOverride); d != "" {
		return filepath.Abs(d)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "DiskVis"), nil
}

// File returns the path of name in the config folder.
func File(name string) (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}
