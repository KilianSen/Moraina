package configdir

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// link makes link point to the folder target: a junction on Windows (no
// privilege needed, as a user's program could), a symbolic link elsewhere.
func link(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// Guard creates the config folder and its subfolders, and refuses any of
// them, or a folder above them, that is a link.
func TestGuard(t *testing.T) {
	t.Cleanup(Release)
	trustOnly(t) // as root, the test's own links would be root's
	base := realTemp(t)
	dir := filepath.Join(base, "Moraina")
	if err := Guard(dir, "scans"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "scans")); err != nil || !fi.IsDir() {
		t.Fatalf("scans not created: %v", err)
	}
	// Files in it can still be written, replaced and deleted.
	f := filepath.Join(dir, "scans", "a.json")
	for range 2 {
		if err := os.WriteFile(f+".tmp", []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(f+".tmp", f); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// Held: it cannot be renamed and replaced by a link.
		if err := os.Rename(dir, dir+".old"); err == nil {
			t.Error("the guarded folder could be renamed")
		}
		scans := filepath.Join(dir, "scans")
		if err := os.Rename(scans, scans+".old"); err == nil {
			t.Error("the guarded subfolder could be renamed")
		}
		if err := os.Remove(scans); err == nil {
			t.Error("the guarded subfolder could be deleted")
		}
	}
	Release()

	protected := realTemp(t)
	// The config folder itself a link.
	linked := filepath.Join(base, "linked")
	link(t, protected, linked)
	if err := Guard(linked, "scans"); !errors.Is(err, errLink) {
		t.Errorf("config folder a link: %v", err)
	}
	// A subfolder a link.
	sub := filepath.Join(base, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	link(t, protected, filepath.Join(sub, "scans"))
	if err := Guard(sub, "scans"); !errors.Is(err, errLink) {
		t.Errorf("subfolder a link: %v", err)
	}
	// A folder above it a link.
	if err := Guard(filepath.Join(linked, "Moraina"), "scans"); !errors.Is(err, errLink) {
		t.Errorf("parent a link: %v", err)
	}
	// Nothing was created through the links.
	if entries, _ := os.ReadDir(protected); len(entries) != 0 {
		t.Errorf("created in the link's target: %v", entries)
	}
	Release()
}

// A Guard that fails keeps none of the folders it opened open: the caller
// may delete them (an elevated instance's private folder), and those of
// another Guard stay held.
func TestGuardFailsOpen(t *testing.T) {
	trustOnly(t)
	base := realTemp(t)
	t.Cleanup(Release) // before the folders are deleted
	kept := filepath.Join(base, "kept")
	if err := Guard(kept); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "Moraina")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A file where the subfolder should be: dir is held by then.
	if err := os.WriteFile(filepath.Join(dir, "scans"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Guard(dir, "scans"); err == nil {
		t.Fatal("a file for a subfolder was accepted")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Errorf("the folder of a failed Guard cannot be deleted: %v", err)
	}
	if runtime.GOOS == "windows" {
		if err := os.Rename(kept, kept+".old"); err == nil {
			t.Error("another Guard's folder was released")
		}
	}
}

// trustOnly makes trustedLink trust the given links only.
func trustOnly(t *testing.T, links ...string) {
	t.Helper()
	old := trustedLink
	trustedLink = func(p string) bool { return slices.Contains(links, p) }
	t.Cleanup(func() { trustedLink = old })
}

// The default rule trusts no link a user made.
func TestSystemLinkUsers(t *testing.T) {
	if runtime.GOOS != "windows" && os.Geteuid() == 0 {
		t.Skip("as root, every link made here is root's")
	}
	l := filepath.Join(realTemp(t), "l")
	link(t, realTemp(t), l)
	if systemLink(l) {
		t.Errorf("a link of the user's trusted: %s", l)
	}
}

// realTemp is t.TempDir with the system's own links resolved (on macOS the
// temp folder is under /var, a link to /private/var): the tests replace
// trustedLink, so a system link in their paths would be refused.
func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
