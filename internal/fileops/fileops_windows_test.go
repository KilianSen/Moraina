package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestTrash moves a file and a folder it created to the Recycle Bin. It
// only runs with MORAINA_TEST_TRASH=1, so the git hooks do not fill the
// developer's Recycle Bin with test files.
func TestTrash(t *testing.T) {
	if os.Getenv("MORAINA_TEST_TRASH") != "1" {
		t.Skip("set MORAINA_TEST_TRASH=1 to test moving files to the Recycle Bin")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "moraina trash test, file.txt")
	folder := filepath.Join(dir, "moraina trash test folder")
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

// A file written through one of its hard links: the folder entry of the
// other name keeps the size it had (NTFS updates only the name written
// through), while the MFT scan reads the file's own record. verify must
// not call that file changed. Nothing is moved.
func TestVerifyHardLinkStaleEntry(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.bin"), filepath.Join(dir, "b.bin")
	if err := os.WriteFile(a, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(a, b); err != nil {
		t.Skip(err)
	}
	f, err := os.OpenFile(b, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(make([]byte, 8192)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(b) // asks the file, like the MFT
	if err != nil {
		t.Fatal(err)
	}
	want := Expect{Kind: KindFile, Size: fi.Size(), MTime: fi.ModTime().Unix()}
	if listed, _ := identify(a); listed.Size == want.Size {
		t.Log("the folder entry of a.bin is up to date: the stale case did not occur")
	}
	if err := verify(a, want); err != nil {
		t.Errorf("verify(a) = %v, want nil (the file did not change)", err)
	}
	// A real change is still found.
	if err := verify(a, Expect{Kind: KindFile, Size: want.Size + 1, MTime: want.MTime}); !errors.Is(err, ErrChanged) {
		t.Errorf("verify(a, other size) = %v, want ErrChanged", err)
	}
}
