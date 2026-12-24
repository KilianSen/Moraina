//go:build !windows

package main

// lockSquatted: only Windows' lock can be taken by another program (the
// macOS and Linux ones are a notification name and a session bus name,
// which a second instance only talks to).
func lockSquatted(string) bool { return false }
