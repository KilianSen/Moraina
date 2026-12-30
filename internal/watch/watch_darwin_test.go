package watch

import "testing"

func TestInTrash(t *testing.T) {
	for path, want := range map[string]bool{
		"/Users/a/.Trash/Projects":           true,
		"/Users/a/.Trash/Projects 2/sub":     true,
		"/Volumes/USB/.Trashes/501/Projects": true,
		"/Users/a/Projects":                  false,
		"/Users/a/.Trash":                    false,
		"/Users/a/Trash/Projects":            false,
		"/Volumes/USB/.Trashes-not/Projects": false,
	} {
		if got := inTrash(path); got != want {
			t.Errorf("inTrash(%s) = %v, want %v", path, got, want)
		}
	}
}
