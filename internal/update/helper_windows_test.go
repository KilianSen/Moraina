package update

import (
	"encoding/hex"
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
	dl := filepath.Join(root, "downloads")
	for _, d := range []string{install, dl} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	installer := filepath.Join(dl, "fakeinst.exe")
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

	code := RunHelper([]string{
		"--wait-pid=0", "--installer=" + installer, "--sha256=" + hex.EncodeToString(sum[:]),
		"--dir=" + install, "--exe=diskvis.exe", "--", "--scan", `C:\a b`,
	})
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
	if code := RunHelper([]string{
		"--installer=" + installer, "--sha256=" + hex.EncodeToString(make([]byte, 32)),
		"--dir=" + install, "--",
	}); code != 1 {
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
