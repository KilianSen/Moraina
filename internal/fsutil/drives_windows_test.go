package fsutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// subst maps a free drive letter to dir for the test (subst needs no
// administrator rights, and the mapping is this logon session's) and
// returns it ("Q:"); the mapping is removed when the test ends.
func subst(t testing.TB, dir string) string {
	t.Helper()
	mask := map[byte]bool{}
	for c := byte('Z'); c >= 'M'; c-- {
		if _, err := os.Stat(string(c) + `:\`); err == nil {
			mask[c] = true
		}
	}
	for c := byte('Z'); c >= 'M'; c-- {
		if mask[c] {
			continue
		}
		drive := string(c) + ":"
		if err := exec.CommandContext(t.Context(), "subst", drive, dir).Run(); err != nil {
			continue
		}
		t.Cleanup(func() {
			_ = exec.CommandContext(context.Background(), "subst", drive, "/D").Run()
			forgetDrives()
		})
		forgetDrives()
		return drive
	}
	t.Skip("no drive letter could be mapped with subst")
	return ""
}

func TestDriveAliasSubst(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	drive := subst(t, dir)
	if got, want := DriveAlias(drive+`\a\b`), filepath.Join(dir, "a", "b"); !strings.EqualFold(got, want) {
		t.Errorf("DriveAlias(%s\\a\\b) = %q, want %q", drive, got, want)
	}
	// A subst drive of a folder on another subst drive leads to the end.
	inner := filepath.Join(dir, "inner")
	if err := os.Mkdir(inner, 0o750); err != nil {
		t.Fatal(err)
	}
	drive2 := subst(t, drive+`\inner`)
	if got := DriveAlias(drive2 + `\x`); !strings.EqualFold(got, filepath.Join(inner, "x")) {
		t.Errorf("DriveAlias(%s\\x) = %q, want %q", drive2, got, filepath.Join(inner, "x"))
	}
	sys := os.Getenv("SystemDrive")
	if sys == "" {
		sys = "C:"
	}
	if got := DriveAlias(sys + `\Windows`); got != "" {
		t.Errorf("DriveAlias of a plain drive = %q, want \"\"", got)
	}
	if got := DriveAlias(`\\server\share\x`); got != "" {
		t.Errorf("DriveAlias of a UNC path = %q, want \"\"", got)
	}
}
