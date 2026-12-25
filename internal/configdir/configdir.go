// Package configdir locates the folder Moraina keeps its files in: the
// window's place, the settings and the user's own cleanup rules.
package configdir

import (
	"os"
	"path/filepath"
)

// EnvOverride names an environment variable that, when set, replaces the
// config folder. Tests and test runs of the app use it so that they never
// touch the user's real settings. An elevated process ignores the value
// it inherits (see override.go).
const EnvOverride = "MORAINA_CONFIG_DIR"

// Dir returns the config folder: $MORAINA_CONFIG_DIR if set, otherwise
// Moraina in the user's config directory (%APPDATA%\Moraina on Windows,
// ~/Library/Application Support/Moraina on macOS, ~/.config/Moraina on
// Linux). It is not created.
func Dir() (string, error) {
	if d := os.Getenv(EnvOverride); d != "" {
		return filepath.Abs(d)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Moraina"), nil
}

// File returns the path of name in the config folder.
func File(name string) (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}
