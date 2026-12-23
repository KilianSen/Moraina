package elevate

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The current user stands in for the Administrators: the folder may be
// written by SYSTEM and the user only. When the tests run elevated (CI
// runners), new folders are owned by the Administrators group, which is
// trusted as owner just as in production.
func userTrust(t *testing.T) (sddl string, trusted []*windows.SID) {
	t.Helper()
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	user := u.User.Sid.String()
	trusted = []*windows.SID{system, u.User.Sid}
	if windows.GetCurrentProcessToken().IsElevated() {
		trusted = append(trusted, admins)
	}
	return "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + user + ")", trusted
}

func makeDir(t *testing.T, dir, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := windows.UTF16PtrFromString(dir)
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err := windows.CreateDirectory(p, &sa); err != nil {
		t.Fatal(err)
	}
}

func asideFolders(t *testing.T, parent string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(parent, "data.untrusted-*"))
	return m
}

func TestSecureDirCreatesAndKeeps(t *testing.T) {
	sddl, trusted := userTrust(t)
	parent := t.TempDir()
	dir := filepath.Join(parent, "data")
	if err := secureDir(dir, sddl, trusted); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Checked again on the next start: kept, with its content.
	if err := secureDir(dir, sddl, trusted); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "keep")); err != nil {
		t.Fatal("a trusted folder was replaced")
	}
	if a := asideFolders(t, parent); len(a) != 0 {
		t.Fatalf("moved aside: %v", a)
	}
	// Held open: it cannot be renamed away while DiskVis runs.
	if err := os.Rename(dir, dir+"-moved"); err == nil {
		t.Fatal("the folder could be renamed while held")
	}
	releaseHeld(t)
}

func TestSecureDirReplacesPlantedFolder(t *testing.T) {
	sddl, trusted := userTrust(t)
	for name, plant := range map[string]string{
		"everyone may write":   "D:P(A;OICI;FA;;;WD)(A;OICI;FA;;;SY)",
		"inherits the profile": "",
	} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "data")
			if plant == "" {
				// Inherited entries include the Administrators and others,
				// untrusted only when the Administrators stand for no one
				// here: elevated (CI runners), the profile's entries are all
				// trusted ones.
				if windows.GetCurrentProcessToken().IsElevated() {
					t.Skip("elevated: the inherited entries are all trusted")
				}
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				makeDir(t, dir, plant)
			}
			if err := os.WriteFile(filepath.Join(dir, "planted"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := secureDir(dir, sddl, trusted); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, "planted")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("planted file still in the folder: %v", err)
			}
			a := asideFolders(t, parent)
			if len(a) != 1 || !strings.Contains(a[0], "untrusted") {
				t.Fatalf("aside: %v", a)
			}
			releaseHeld(t)
		})
	}
}

func TestSecureDirRefusesJunction(t *testing.T) {
	sddl, trusted := userTrust(t)
	parent := t.TempDir()
	target := filepath.Join(parent, "target")
	makeDir(t, target, sddl)
	dir := filepath.Join(parent, "data")
	// A junction needs no privilege, unlike a symbolic link.
	if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", dir, target).CombinedOutput(); err != nil {
		t.Skipf("no junction: %v %s", err, out)
	}
	h, err := holdDir(windowsPtr(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := trustedDir(h, trusted); !errors.Is(err, errUntrusted) {
		t.Fatalf("a link passed: %v", err)
	}
}

func windowsPtr(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

// releaseHeld closes the handles secureDir keeps, so TempDir can clean up.
func releaseHeld(t *testing.T) {
	t.Helper()
	heldDirs.mu.Lock()
	defer heldDirs.mu.Unlock()
	for _, h := range heldDirs.handles {
		_ = windows.CloseHandle(h)
	}
	heldDirs.handles = nil
}

// junction makes link a junction to target (no privilege needed).
func junction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("no junction: %v %s", err, out)
	}
}

// %LOCALAPPDATA%\DiskVis replaced by a junction: the elevated instance
// must not create or remove anything through it.
func TestRealDirRefusesJunction(t *testing.T) {
	parent := t.TempDir()
	t.Cleanup(func() { releaseHeld(t) }) // before TempDir's cleanup
	target := filepath.Join(parent, "elsewhere")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "DiskVis")
	junction(t, link, target)
	if err := realDir(link); !errors.Is(err, errUntrusted) {
		t.Errorf("a junction passed: %v", err)
	}
	plain := filepath.Join(parent, "real", "DiskVis")
	if err := realDir(plain); err != nil {
		t.Fatal(err)
	}
	// Held: it cannot be swapped for a junction now.
	if err := os.Rename(plain, plain+"-moved"); err == nil {
		t.Error("a held folder could be renamed")
	}
}

func TestRemoveTrustedDir(t *testing.T) {
	sddl, trusted := userTrust(t)
	parent := t.TempDir()

	// The folder 2026.12.0 made (here: trusted accounts only) goes, with
	// its content.
	old := filepath.Join(parent, "WebView2-Administrator")
	makeDir(t, old, sddl)
	if err := os.MkdirAll(filepath.Join(old, "EBWebView", "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "EBWebView", "Local State"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := removeTrustedDir(old, trusted); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("not removed: %v", err)
	}

	// A junction is left alone, and so is what it points to.
	victim := filepath.Join(parent, "victim")
	makeDir(t, victim, sddl)
	if err := os.WriteFile(filepath.Join(victim, "precious"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	junction(t, old, victim)
	if err := removeTrustedDir(old, trusted); !errors.Is(err, errUntrusted) {
		t.Errorf("junction: %v", err)
	}
	if _, err := os.Stat(filepath.Join(victim, "precious")); err != nil {
		t.Errorf("removed through a junction: %v", err)
	}
	_ = os.Remove(old)

	// A folder others may change (inherited from the temporary folder)
	// is left alone: links could be put into it while it is emptied.
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := removeTrustedDir(old, trusted); !errors.Is(err, errUntrusted) && !windows.GetCurrentProcessToken().IsElevated() {
		t.Errorf("untrusted folder: %v", err)
	}
}
