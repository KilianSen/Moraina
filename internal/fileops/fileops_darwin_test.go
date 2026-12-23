package fileops

import (
	"errors"
	"testing"
)

func TestFinderRefused(t *testing.T) {
	for msg, want := range map[string]bool{
		"execution error: Not authorized to send Apple events to Finder. (-1743): exit status 1": true,
		"execution error: Finder got an error: AppleEvent timed out. (-1712): exit status 1":     false,
		"(-1744)": true,
		"-17430":  false,
	} {
		if got := finderRefused(errors.New(msg)); got != want {
			t.Errorf("%q: %v, want %v", msg, got, want)
		}
	}
}
