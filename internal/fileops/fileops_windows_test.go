package fileops

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTrash moves a file and a folder it created to the Recycle Bin. It
// only runs with DISKVIS_TEST_TRASH=1, so the git hooks do not fill the
// developer's Recycle Bin with test files.
func TestTrash(t *testing.T) {
	if os.Getenv("DISKVIS_TEST_TRASH") != "1" {
		t.Skip("set DISKVIS_TEST_TRASH=1 to test moving files to the Recycle Bin")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "diskvis trash test, file.txt")
	folder := filepath.Join(dir, "diskvis trash test folder")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(folder, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "sub", "f.txt"), []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, folder} {
		if err := Trash(p, expectOf(t, p), 0); err != nil {
			t.Fatalf("Trash(%q) = %v", p, err)
		}
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%q still exists after Trash (%v)", p, err)
		}
	}
}
