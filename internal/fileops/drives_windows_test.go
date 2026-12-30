package fileops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"moraina/internal/fsutil"
)

// substDrive maps a free drive letter to dir with subst (no administrator
// rights needed; this logon session's only) and returns it ("Q:"); the
// mapping is removed when the test ends.
func substDrive(t *testing.T, dir string) string {
	t.Helper()
	for c := byte('Z'); c >= 'M'; c-- {
		drive := string(c) + ":"
		if _, err := os.Stat(drive + `\`); err == nil {
			continue
		}
		if err := exec.CommandContext(t.Context(), "subst", drive, dir).Run(); err != nil {
			continue
		}
		t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "subst", drive, "/D").Run() })
		deadline := time.Now().Add(5 * time.Second)
		// Another test process may have used the letter a moment ago:
		// wait until it stands for dir.
		for !strings.EqualFold(filepath.Clean(fsutil.DriveAlias(drive+`\`)), filepath.Clean(dir)) && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		return drive
	}
	t.Skip("no drive letter could be mapped with subst")
	return ""
}

// TestSubstSpellings checks that the rules about paths see through a subst
// drive: a protected folder or a system folder is the same folder under
// the drive letter, whether or not the path exists.
func TestSubstSpellings(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	drive := substDrive(t, dir)
	if got := spellings(drive + `\missing\x`); !slices.ContainsFunc(got, func(s string) bool {
		return strings.EqualFold(s, filepath.Join(dir, "missing", "x"))
	}) {
		t.Errorf("spellings(%s\\missing\\x) = %q, want %s among them", drive, got, filepath.Join(dir, "missing", "x"))
	}
	prot := filepath.Join(dir, "keep")
	if err := CheckProtected(drive+`\keep\file`, []string{prot}); err == nil {
		t.Error("a protected folder is not protected through a subst drive")
	}
	if err := CheckProtected(filepath.Join(prot, "file"), []string{drive + `\keep`}); err == nil {
		t.Error("a protected path spelled with a subst drive does not protect the folder")
	}
	if err := CheckProtected(filepath.Join(dir, "other"), []string{drive + `\keep`}); err != nil {
		t.Errorf("an unprotected folder is refused: %v", err)
	}
}

// TestSubstSystemFolder checks that a profile folder reached through a
// subst drive of the home folder is refused like the folder itself. Only
// the checks run: nothing is moved.
func TestSubstSystemFolder(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	if _, err := os.Stat(filepath.Join(home, "Desktop")); err != nil {
		t.Skip("no Desktop folder")
	}
	drive := substDrive(t, home)
	err = CanTrash(drive+`\Desktop`, Expect{Kind: KindDir})
	if !errors.Is(err, ErrSystemFolder) {
		t.Errorf("CanTrash(%s\\Desktop) = %v, want %v", drive, err, ErrSystemFolder)
	}
}
