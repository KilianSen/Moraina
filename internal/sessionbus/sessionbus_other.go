//go:build !linux || android

package sessionbus

// Available is always true: only Linux uses the session bus.
func Available() (bool, error) { return true, nil }

// TrayHost is always true: Windows and macOS always show tray icons.
func TrayHost() bool { return true }
