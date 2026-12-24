package main

import "testing"

// skipInServerMode skips a test of what a server build turns off.
func skipInServerMode(t *testing.T) {
	t.Helper()
	if serverMode {
		t.Skip("turned off in server mode (servermode.go)")
	}
}
