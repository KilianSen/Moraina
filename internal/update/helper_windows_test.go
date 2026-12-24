package update

import (
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestHelperRunsInstaller runs the installer helper with stand-ins for the
// installer and the installed DiskVis, built from testdata: neither asks
// for elevation, nothing outside the test's folders is touched.
func TestHelperRunsInstaller(t *testing.T) {
	if testing.Short() {
		t.Skip("builds two programs")
	}
	root := t.TempDir()
	install := filepath.Join(root, "inst dir")
	updates := filepath.Join(root, "updates")
	dl := filepath.Join(updates, "2026.12.3")
	for _, d := range []string{install, dl} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	installer := filepath.Join(dl, "diskvis-2026.12.3-windows-amd64-setup.exe")
	build := func(pkg, out string) {
		cmd := exec.CommandContext(t.Context(), "go", "build", "-o", out, "./testdata/"+pkg)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("building %s: %v\n%s", pkg, err, b)
		}
	}
	build("fakeinstaller", installer)
	build("fakeapp", filepath.Join(install, "diskvis.exe"))
	sum, err := FileSHA256(installer)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv := newKey(t)
	sign := func(sum [32]byte) {
		t.Helper()
		sums := []byte(hex.EncodeToString(sum[:]) + "  " + filepath.Base(installer) + "\n")
		if err := saveSums(dl, sums, Sign(sums, priv)); err != nil {
			t.Fatal(err)
		}
	}
	sign(sum)
	cfg := helperConfig{
		key: pub, updates: updates, target: Target{OS: "windows", Arch: "amd64", Kind: KindInstaller},
		installDir: func(d string) bool { return d == install },
	}

	code := runHelper([]string{
		"--wait-pid=0", "--installer=" + installer,
		"--dir=" + install, "--exe=diskvis.exe", "--", "--scan", `C:\a b`,
	}, cfg)
	if code != 0 {
		t.Fatalf("helper exit code %d", code)
	}
	if b, err := os.ReadFile(filepath.Join(install, "installed.txt")); err != nil || string(b) != "silent" {
		t.Fatalf("installer did not run silently into %s: %q %v", install, b, err)
	}
	launched := filepath.Join(install, "launched.txt")
	deadline := time.Now().Add(20 * time.Second)
	for {
		b, err := os.ReadFile(launched)
		if err == nil && len(b) > 0 {
			if string(b) != "--scan\n"+`C:\a b` {
				t.Errorf("relaunched with %q", b)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the installed DiskVis was not started again")
		}
		time.Sleep(100 * time.Millisecond)
	}

	// A tampered installer is not run, and the old DiskVis starts again.
	_ = os.Remove(launched)
	_ = os.Remove(filepath.Join(install, "installed.txt"))
	sign([32]byte{})
	if code := runHelper([]string{
		"--installer=" + installer, "--dir=" + install, "--",
	}, cfg); code != 1 {
		t.Errorf("tampered installer: exit code %d", code)
	}
	if _, err := os.Stat(filepath.Join(install, "installed.txt")); err == nil {
		t.Error("a tampered installer ran")
	}
	deadline = time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(launched); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("DiskVis was not started again after a failed update")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestHeldInstaller checks what the helper relies on to run what it
// verified: while the installer is held open it cannot be changed,
// replaced or renamed, nor can its folders, and it can still be run.
func TestHeldInstaller(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "updates", "2026.12.3")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inst := filepath.Join(dir, "setup.exe")
	if err := copyFile(exe, inst, 0o700); err != nil {
		t.Fatal(err)
	}
	want, err := FileSHA256(inst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openVerified(inst, [32]byte{}); !errors.Is(err, ErrBadChecksum) {
		t.Fatalf("wrong checksum: %v", err)
	}
	f, err := openVerified(inst, want)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inst, []byte("evil"), 0o600); err == nil {
		t.Error("the held installer could be overwritten")
	}
	if err := os.Rename(inst, inst+".x"); err == nil {
		t.Error("the held installer could be renamed")
	}
	if err := os.Remove(inst); err == nil {
		t.Error("the held installer could be deleted")
	}
	for _, d := range []string{dir, filepath.Dir(dir)} {
		if err := os.Rename(d, d+"-moved"); err == nil {
			t.Errorf("%s could be renamed while the installer is held", d)
		}
	}
	// The test binary stands in for the installer: it runs no tests.
	if out, err := exec.CommandContext(t.Context(), inst, "-test.run=^$").CombinedOutput(); err != nil {
		t.Errorf("running the held installer: %v\n%s", err, out)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+"-moved"); err != nil {
		t.Errorf("released: %v", err)
	}

	// A link is refused, not followed.
	link := filepath.Join(root, "link.exe")
	if err := os.Symlink(filepath.Join(dir+"-moved", "setup.exe"), link); err == nil {
		if f, err := openVerified(link, want); err == nil {
			_ = f.Close()
			t.Error("followed a link")
		}
	}
}
