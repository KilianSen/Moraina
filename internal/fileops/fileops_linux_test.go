package fileops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTrashSpec(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	trashDir := filepath.Join(tmp, "data", "Trash")

	// Two items with the same name, one a folder, and a name that needs escaping.
	paths := []string{
		filepath.Join(tmp, "a", "same name%.txt"),
		filepath.Join(tmp, "b", "same name%.txt"),
	}
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(paths[0], []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(paths[1], 0o755); err != nil {
		t.Fatal(err)
	}

	for _, p := range paths {
		if err := Trash(p); err != nil {
			t.Fatalf("Trash(%q) = %v", p, err)
		}
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%q still exists (%v)", p, err)
		}
	}

	if b, err := os.ReadFile(filepath.Join(trashDir, "files", "same name%.txt")); err != nil || string(b) != "first" {
		t.Fatalf("trashed file: %q, %v", b, err)
	}
	if fi, err := os.Stat(filepath.Join(trashDir, "files", "same name%.txt.2")); err != nil || !fi.IsDir() {
		t.Fatalf("second item not trashed under a new name: %v", err)
	}
	info, err := os.ReadFile(filepath.Join(trashDir, "info", "same name%.txt.2.trashinfo"))
	if err != nil {
		t.Fatal(err)
	}
	want := "[Trash Info]\nPath=" + filepath.Join(tmp, "b") + "/same%20name%25.txt\nDeletionDate="
	if !strings.HasPrefix(string(info), want) {
		t.Fatalf("trashinfo = %q, want prefix %q", info, want)
	}
	date := strings.TrimSpace(strings.TrimPrefix(string(info), want))
	if _, err := time.ParseInLocation("2006-01-02T15:04:05", date, time.Local); err != nil {
		t.Fatalf("deletion date %q: %v", date, err)
	}
}

func TestTrashRelativeToTopdir(t *testing.T) {
	tmp := t.TempDir()
	trashDir := filepath.Join(tmp, ".Trash-1000")
	if err := makeTrashDir(trashDir); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(tmp, "dir", "f")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := moveToTrash(p, trashDir, tmp, time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	info, err := os.ReadFile(filepath.Join(trashDir, "info", "f.trashinfo"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "[Trash Info]\nPath=dir/f\nDeletionDate=2026-01-02T03:04:05\n"; string(info) != want {
		t.Fatalf("trashinfo = %q, want %q", info, want)
	}
}
