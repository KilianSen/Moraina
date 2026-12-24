//go:build !windows

package configdir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// The system's own links (on macOS /var, /tmp and /etc lead to /private,
// on merged-/usr Linux /bin to /usr/bin) are trusted; a folder of the
// user's is not root's.
func TestSystemLink(t *testing.T) {
	for _, p := range []string{"/var", "/tmp", "/etc", "/bin", "/lib", "/sbin"} {
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode()&fs.ModeSymlink == 0 || !ownedByRoot(p, false) {
			continue
		}
		if !systemLink(p) {
			t.Errorf("the system's link %s not trusted", p)
		}
	}
	if os.Geteuid() == 0 {
		return
	}
	// A folder of the user's, even one root could not have been tricked
	// into: its entries are the user's to replace.
	dir := realTemp(t)
	if ownedByRoot(dir, true) {
		t.Errorf("the user's folder %s counted as root's", dir)
	}
}

// A link of the system's own above the config folder (macOS's /var, where
// the temporary folders are) is followed; a link of the user's below it is
// still refused, and so is any link the default rule does not trust.
// (Windows trusts no link: there the folder held must be at its path.)
func TestGuardTrustedLink(t *testing.T) {
	t.Cleanup(Release)
	base := realTemp(t)
	private := filepath.Join(base, "private")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	sys := filepath.Join(base, "var")
	link(t, private, sys)
	planted := filepath.Join(private, "planted")
	link(t, realTemp(t), planted)

	trustOnly(t, sys)
	if err := Guard(filepath.Join(sys, "folders", "Moraina"), "scans"); err != nil {
		t.Errorf("below a trusted link: %v", err)
	}
	if _, err := os.Stat(filepath.Join(private, "folders", "Moraina", "scans")); err != nil {
		t.Errorf("not created: %v", err)
	}
	Release()
	if err := Guard(filepath.Join(sys, "planted", "Moraina"), "scans"); !errors.Is(err, errLink) {
		t.Errorf("a user's link below a trusted one: %v", err)
	}

	trustOnly(t)
	if err := Guard(filepath.Join(sys, "other", "Moraina")); !errors.Is(err, errLink) {
		t.Errorf("an untrusted link: %v", err)
	}
	Release()
}
