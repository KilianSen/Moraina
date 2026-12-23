//go:build !windows

package health

import (
	"os"
	"path/filepath"
	"testing"
)

// A smartctl in a folder an ordinary user owns is not run as root.
func TestSmartctlTrustedUserFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the temporary folder is root's")
	}
	p := filepath.Join(t.TempDir(), "smartctl")
	if err := os.WriteFile(p, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if smartctlTrusted(p) {
		t.Errorf("%s (owned by uid %d) trusted", p, os.Geteuid())
	}
	if smartctlTrusted(filepath.Join(t.TempDir(), "missing")) {
		t.Error("a missing file trusted")
	}
}
