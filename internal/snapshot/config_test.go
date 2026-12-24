package snapshot

import (
	"os"
	"testing"

	"moraina/internal/configdir"
)

// TestMain points the config folder at a temporary one, so that no test
// writes to the user's (saving a snapshot creates the install ID there).
// Tests that look at the config folder set their own.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "moraina-config-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv(configdir.EnvOverride, dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
