package fileops

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// junction makes link a junction to target (no privilege needed).
func junction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("no junction: %v %s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(link) }) // the link only, never its target
}

// A junction to the system drive: <link>\Windows is the Windows folder.
func TestCanTrashThroughJunction(t *testing.T) {
	winDir := os.Getenv("SystemRoot")
	if winDir == "" {
		t.Skip("no SystemRoot")
	}
	link := filepath.Join(t.TempDir(), "drive")
	junction(t, link, filepath.VolumeName(winDir)+`\`)
	err := CanTrash(filepath.Join(link, filepath.Base(winDir)), Expect{Kind: KindDir})
	if !errors.Is(err, ErrSystemFolder) {
		t.Errorf("the Windows folder through a junction: %v", err)
	}
}

func TestCheckProtectedThroughLinksAndShortNames(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "precious folder with a long name")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	junction(t, link, target)
	for _, c := range []struct{ path, prot string }{
		{filepath.Join(link, "a.txt"), target},
		{filepath.Join(target, "a.txt"), link},
		{strings.ReplaceAll(filepath.Join(link, "a.txt"), `\`, "/"), target},
	} {
		if err := CheckProtected(c.path, []string{c.prot}); err == nil {
			t.Errorf("%s with %s protected: allowed", c.path, c.prot)
		}
	}

	short := make([]uint16, windows.MAX_PATH)
	p, _ := windows.UTF16PtrFromString(target)
	n, err := windows.GetShortPathName(p, &short[0], uint32(len(short)))
	if err != nil || n == 0 || strings.EqualFold(windows.UTF16ToString(short[:n]), target) {
		t.Log("no 8.3 names on this volume")
		return
	}
	s := windows.UTF16ToString(short[:n])
	if err := CheckProtected(filepath.Join(s, "a.txt"), []string{target}); err == nil {
		t.Errorf("%s (short name) allowed", s)
	}
	if err := CheckProtected(filepath.Join(target, "a.txt"), []string{s}); err == nil {
		t.Errorf("protected as %s (short name): allowed", s)
	}
	// The link itself is moved, not its target: allowed.
	if err := CheckProtected(link, []string{target}); err != nil {
		t.Errorf("the link itself: %v", err)
	}
}

func TestRecyclableForwardSlashes(t *testing.T) {
	path := strings.ReplaceAll(filepath.Join(t.TempDir(), "dot.", "x"), `\`, "/")
	if err := recyclable(path, 0); err == nil || !strings.Contains(err.Error(), "ends in a dot") {
		t.Errorf("recyclable(%s) = %v", path, err)
	}
}
