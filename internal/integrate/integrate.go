// Package integrate registers Moraina with the desktop: starting it when
// the user logs in (minimised to the tray) and a "Scan with Moraina" entry
// in the file manager's context menu.
//
//   - Windows: per-user registry entries, a value under
//     HKCU\Software\Microsoft\Windows\CurrentVersion\Run and verbs under
//     HKCU\Software\Classes\{Directory,Drive,Directory\Background}\shell.
//   - macOS: a LaunchAgent in ~/Library/LaunchAgents and a Finder Quick
//     Action (an Automator service) in ~/Library/Services.
//   - Linux: an XDG autostart entry in ~/.config/autostart, and actions for
//     the file managers found: a Nautilus script, a Dolphin service menu and
//     a Nemo action.
//
// Nothing is written unless the user asks for it, and only for the current
// user: no administrator rights are needed. Every location is injectable
// (see Options), so tests run against throwaway folders and registry keys.
package integrate

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// App describes the program to register.
type App struct {
	// Exe is the absolute path of the executable.
	Exe string
	// Name is the product name, "Moraina".
	Name string
	// ID is the reverse-DNS identifier, "com.kiliansen.moraina".
	ID string
}

// TrayArg is the argument the autostart entry passes, so that Moraina
// starts minimised to the tray.
const TrayArg = "--tray"

// ScanArg precedes the folder the context menu entry passes.
const ScanArg = "--scan"

// MenuLabel is the context menu entry's text.
const MenuLabel = "Scan with Moraina"

// Status describes one integration.
type Status struct {
	// Supported: this platform offers it.
	Supported bool `json:"supported"`
	// Installed: the entry exists.
	Installed bool `json:"installed"`
	// Current: the entry starts this executable (it may point at another
	// copy of Moraina, which installing again corrects).
	Current bool `json:"current"`
	// Where lists the entries, registry keys or files, for the user.
	Where []string `json:"where"`
	// Note explains a limitation of the platform.
	Note string `json:"note,omitempty"`
}

// ErrUnsupported is returned where a platform offers no such integration.
var ErrUnsupported = errors.ErrUnsupported

// backend is one platform's way of registering Moraina.
type backend interface {
	autostart() (Status, error)
	setAutostart(on bool) error
	contextMenu() (Status, error)
	setContextMenu(on bool) error
}

// Options replaces the locations a backend writes to; empty fields keep
// the real ones.
type Options struct {
	// GOOS selects the backend, runtime.GOOS by default. The macOS and
	// Linux backends only write files, so tests can run them anywhere.
	GOOS string
	// Home replaces the home folder (macOS, Linux).
	Home string
	// ConfigHome replaces $XDG_CONFIG_HOME (Linux).
	ConfigHome string
	// DataHome replaces $XDG_DATA_HOME (Linux).
	DataHome string
	// HasCommand reports whether a program is installed (Linux: which file
	// managers to add actions for). By default it looks in $PATH.
	HasCommand func(name string) bool
	// RegistryBase replaces HKCU\Software (Windows): keys are created
	// below HKCU\<RegistryBase>.
	RegistryBase string
}

// Integrator registers one App.
type Integrator struct {
	b backend
}

// New returns an Integrator for app at the real locations of this platform.
func New(app App) *Integrator { return NewWith(app, Options{}) }

// NewWith returns an Integrator for app with the locations in opts.
func NewWith(app App, opts Options) *Integrator {
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	home := opts.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	switch goos {
	case "windows":
		return &Integrator{b: newWindows(app, opts.RegistryBase)}
	case "darwin":
		return &Integrator{b: &mac{app: app, home: home, refresh: opts.Home == ""}}
	case "linux", "freebsd", "openbsd", "netbsd", "dragonfly":
		x := &xdg{app: app, config: opts.ConfigHome, data: opts.DataHome, has: opts.HasCommand}
		if x.config == "" {
			x.config = xdgDir("XDG_CONFIG_HOME", home, ".config")
		}
		if x.data == "" {
			x.data = xdgDir("XDG_DATA_HOME", home, filepath.Join(".local", "share"))
		}
		if x.has == nil {
			x.has = lookPath
		}
		return &Integrator{b: x}
	}
	return &Integrator{b: none{}}
}

// xdgDir returns $env if it is an absolute path, else home/def.
func xdgDir(env, home, def string) string {
	if d := os.Getenv(env); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(home, def)
}

// Autostart reports whether Moraina starts when the user logs in.
func (i *Integrator) Autostart() (Status, error) { return i.b.autostart() }

// SetAutostart adds or removes the autostart entry.
func (i *Integrator) SetAutostart(on bool) error { return i.b.setAutostart(on) }

// ContextMenu reports whether the file manager offers "Scan with Moraina".
func (i *Integrator) ContextMenu() (Status, error) { return i.b.contextMenu() }

// SetContextMenu adds or removes the context menu entries.
func (i *Integrator) SetContextMenu(on bool) error { return i.b.setContextMenu(on) }

// none is a platform without integrations.
type none struct{}

func (none) autostart() (Status, error)   { return Status{Where: []string{}}, nil }
func (none) setAutostart(bool) error      { return ErrUnsupported }
func (none) contextMenu() (Status, error) { return Status{Where: []string{}}, nil }
func (none) setContextMenu(bool) error    { return ErrUnsupported }

// writeFile writes data to path, creating its folder, with mode perm.
func writeFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, perm); err != nil {
		return err
	}
	// WriteFile keeps the mode of a file that exists.
	return os.Chmod(path, perm)
}

// removeFile removes path; a missing file is not an error.
func removeFile(path string) error {
	if err := os.RemoveAll(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// exists reports whether path exists.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
