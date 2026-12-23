package fileops

import (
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
