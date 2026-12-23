//go:build !windows

package main

// supportsMica reports whether the system has the Mica backdrop: only Windows.
func supportsMica() bool { return false }
