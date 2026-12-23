package fileops

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
)

// The checks run before any platform code, so these never reach the file
// manager or the trash.
func TestCheck(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for name, fn := range map[string]func(string) error{"Reveal": Reveal, "Open": Open, "Trash": Trash} {
		if err := fn(missing); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s(missing) = %v, want ErrNotExist", name, err)
		}
		if err := fn("relative"); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("%s(relative) = %v, want ErrInvalid", name, err)
		}
	}
}
