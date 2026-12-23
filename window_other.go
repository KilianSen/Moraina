//go:build !windows

package main

// supportsMica reports whether the system has the Mica backdrop: only Windows.
func supportsMica() bool { return false }

// setNativeDark does nothing: only Windows windows take the app's theme
// (macOS and Linux follow the system).
func setNativeDark(uintptr, bool) {}
