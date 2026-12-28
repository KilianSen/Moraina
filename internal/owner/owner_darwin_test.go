package owner

import (
	"os"
	"os/user"
	"path/filepath"
	"testing"
)

// On macOS the accounts are in Directory Services, not /etc/passwd: the
// names must still come back (also without cgo), for the user and root.
func TestOfOnAMac(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	f := filepath.Join(t.TempDir(), "mine")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{f: me.Username, "/": "root", "/System": "root"} {
		if got, err := Of(path); err != nil || got != want {
			t.Errorf("Of(%s) = %q, %v; want %q", path, got, err, want)
		}
	}
	// A link is its own: /var -> private/var belongs to root, like its target.
	if got, err := Of("/var"); err != nil || got != "root" {
		t.Errorf("Of(/var) = %q, %v", got, err)
	}
}
