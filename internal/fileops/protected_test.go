package fileops

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCheckProtected(t *testing.T) {
	root := t.TempDir()
	keep := filepath.Join(root, "work", "keep")
	list := []string{"", keep}
	for path, want := range map[string]string{
		keep:                                  "is protected",
		filepath.Join(keep, "a", "b.txt"):     "is protected",
		filepath.Join(root, "work"):           "contains",
		root:                                  "contains",
		filepath.Join(root, "work", "keeper"): "",
		filepath.Join(root, "work", "other"):  "",
	} {
		err := CheckProtected(path, list)
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v, want allowed", path, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: %v, want %q", path, err, want)
		}
	}
	if runtime.GOOS == "windows" {
		if CheckProtected(strings.ToUpper(keep), list) == nil {
			t.Error("case is not ignored on Windows")
		}
	}
}

// A symbolic link in a folder does not get around a protected path.
func TestCheckProtectedThroughSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "precious")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symbolic link: %v", err)
	}
	if err := CheckProtected(filepath.Join(link, "a.txt"), []string{target}); err == nil {
		t.Error("through a link: allowed")
	}
	if err := CheckProtected(filepath.Join(target, "a.txt"), []string{link}); err == nil {
		t.Error("protected as a link: allowed")
	}
}
