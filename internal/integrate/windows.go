//go:build windows

package integrate

import (
	"errors"
	"strings"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

// winReg integrates with Windows through per-user registry entries below
// HKCU\<base> (base is "Software" outside tests).
type winReg struct {
	app  App
	base string
}

func newWindows(app App, base string) backend {
	if base == "" {
		base = "Software"
	}
	return &winReg{app: app, base: base}
}

// runKey holds the programs started when the user logs in.
func (w *winReg) runKey() string { return w.base + `\Microsoft\Windows\CurrentVersion\Run` }

// verbKeys are the context menu verbs: on a folder, on a drive and on the
// background of an open folder.
func (w *winReg) verbKeys() []string {
	classes := w.base + `\Classes\`
	return []string{
		classes + `Directory\shell\Moraina`,
		classes + `Drive\shell\Moraina`,
		classes + `Directory\Background\shell\Moraina`,
	}
}

// quoteArg quotes a path for a command line.
func quoteArg(s string) string { return syscall.EscapeArg(s) }

// AutostartCommand is the command line of the autostart entry.
func (w *winReg) autostartCommand() string { return `"` + w.app.Exe + `" ` + TrayArg }

// verbCommand is the context menu command. %V is the folder (or drive, or
// the open folder for the background verb). A drive comes as "C:\", whose
// backslash escapes the closing quote under the usual command-line rules;
// Moraina's argument parser turns the stray quote back into a backslash.
func (w *winReg) verbCommand() string { return `"` + w.app.Exe + `" ` + ScanArg + ` "%V"` }

func (w *winReg) autostart() (Status, error) {
	st := Status{Supported: true, Where: []string{}}
	k, err := registry.OpenKey(registry.CURRENT_USER, w.runKey(), registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	defer func() { _ = k.Close() }()
	v, _, err := k.GetStringValue(w.app.Name)
	if errors.Is(err, registry.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Installed = true
	st.Current = strings.EqualFold(v, w.autostartCommand())
	st.Where = []string{`HKEY_CURRENT_USER\` + w.runKey() + ` → ` + w.app.Name}
	return st, nil
}

func (w *winReg) setAutostart(on bool) error {
	if !on {
		k, err := registry.OpenKey(registry.CURRENT_USER, w.runKey(), registry.SET_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer func() { _ = k.Close() }()
		if err := k.DeleteValue(w.app.Name); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, w.runKey(), registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = k.Close() }()
	return k.SetStringValue(w.app.Name, w.autostartCommand())
}

func (w *winReg) contextMenu() (Status, error) {
	st := Status{
		Supported: true,
		Current:   true,
		Where:     []string{},
		Note: "Windows 11 shows it under “Show more options” (or Shift+right-click): " +
			"the new context menu only lists apps installed as a package.",
	}
	for _, key := range w.verbKeys() {
		k, err := registry.OpenKey(registry.CURRENT_USER, key+`\command`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("")
		_ = k.Close()
		if err != nil {
			continue
		}
		st.Installed = true
		st.Where = append(st.Where, `HKEY_CURRENT_USER\`+key)
		if !strings.EqualFold(v, w.verbCommand()) {
			st.Current = false
		}
	}
	if !st.Installed {
		st.Current = false
	}
	return st, nil
}

func (w *winReg) setContextMenu(on bool) error {
	if !on {
		keys := w.verbKeys()
		errs := make([]error, 0, len(keys))
		for _, key := range keys {
			errs = append(errs, deleteTree(registry.CURRENT_USER, key))
		}
		return errors.Join(errs...)
	}
	for _, key := range w.verbKeys() {
		if err := w.writeVerb(key); err != nil {
			return err
		}
	}
	return nil
}

func (w *winReg) writeVerb(key string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	err = errors.Join(
		k.SetStringValue("", MenuLabel),
		k.SetStringValue("Icon", quoteArg(w.app.Exe)+",0"),
	)
	_ = k.Close()
	if err != nil {
		return err
	}
	c, _, err := registry.CreateKey(registry.CURRENT_USER, key+`\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	return c.SetStringValue("", w.verbCommand())
}

// deleteTree deletes key and everything below it; a missing key is not an
// error.
func deleteTree(root registry.Key, key string) error {
	k, err := registry.OpenKey(root, key, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	subs, err := k.ReadSubKeyNames(-1)
	_ = k.Close()
	if err != nil {
		return err
	}
	for _, s := range subs {
		if err := deleteTree(root, key+`\`+s); err != nil {
			return err
		}
	}
	if err := registry.DeleteKey(root, key); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
