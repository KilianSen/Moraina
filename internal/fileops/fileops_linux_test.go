package fileops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// allowTmpfs lets a test trash in its temporary folder, which may be on a
// tmpfs.
func allowTmpfs(t *testing.T) {
	t.Helper()
	refuseTmpfs = false
	t.Cleanup(func() { refuseTmpfs = true })
}

// An item on a tmpfs is refused before anything is moved.
func TestTmpfsRefused(t *testing.T) {
	dir, err := os.MkdirTemp("/dev/shm", "diskvis-test-")
	if err != nil {
		t.Skip("no /dev/shm:", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil || st.Type != unix.TMPFS_MAGIC {
		t.Skip("/dev/shm is not a tmpfs")
	}
	if err := canTrash(dir, Expect{Kind: KindDir}); err == nil {
		t.Error("canTrash accepted an item on a tmpfs")
	}
}

// The home trash is protected where XDG_DATA_HOME puts it and where it
// usually is.
func TestProtectedTrashBoth(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "data"))
	for _, p := range []string{
		filepath.Join(os.Getenv("XDG_DATA_HOME"), "Trash", "files", "x"),
		filepath.Join(home, ".local", "share", "Trash", "files", "x"),
	} {
		if protectedPart(p) == "" {
			t.Errorf("%s is not protected", p)
		}
	}
}

func TestTrashSpec(t *testing.T) {
	allowTmpfs(t)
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
		if err := Trash(p, expectOf(t, p), 0); err != nil {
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

func TestTrashName(t *testing.T) {
	long := strings.Repeat("é", 200) // 400 bytes
	for _, i := range []int{1, 2, 1000} {
		name := trashName(long, i)
		if n := len(name + ".trashinfo"); n > maxName {
			t.Errorf("trashName(%d) info name is %d bytes", i, n)
		}
		if !utf8.ValidString(name) {
			t.Errorf("trashName(%d) split a character: %q", i, name)
		}
	}
	if got := trashName("a.txt", 3); got != "a.txt.3" {
		t.Errorf("trashName(a.txt, 3) = %q", got)
	}
}

// An item with a name too long for its .trashinfo file is stored under a
// shorter name; the info file keeps the full path.
func TestTrashLongName(t *testing.T) {
	allowTmpfs(t)
	tmp := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	p := filepath.Join(tmp, strings.Repeat("n", 250))
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Trash(p, expectOf(t, p), 0); err != nil {
		t.Fatal(err)
	}
	short := trashName(filepath.Base(p), 1)
	info, err := os.ReadFile(filepath.Join(tmp, "data", "Trash", "info", short+".trashinfo"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(info), "Path="+p+"\n") {
		t.Fatalf("trashinfo = %q", info)
	}
}

// A trash directory (or its files/info) that is a symlink or writable by
// others is not used: the item could end up elsewhere or be removed.
func TestUnsafeTrashDir(t *testing.T) {
	tmp := t.TempDir()
	elsewhere := filepath.Join(tmp, "elsewhere")
	if err := os.MkdirAll(filepath.Join(elsewhere, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(tmp, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := makeTrashDir(filepath.Join(tmp, "linked")); err == nil {
		t.Error("makeTrashDir accepted a symlink")
	}

	open := filepath.Join(tmp, "open")
	if err := os.MkdirAll(filepath.Join(open, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(open, "files"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := makeTrashDir(open); err == nil {
		t.Error("makeTrashDir accepted a world-writable files directory")
	}

	created := filepath.Join(tmp, "new")
	if err := makeTrashDir(created); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{created, filepath.Join(created, "files"), filepath.Join(created, "info")} {
		if fi, err := os.Lstat(d); err != nil || fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s: mode %v, %v; want private", d, fi.Mode(), err)
		}
	}
}

func TestRenameNoReplace(t *testing.T) {
	tmp := t.TempDir()
	src, dst := filepath.Join(tmp, "src"), filepath.Join(tmp, "dst")
	for _, p := range []string{src, dst} {
		if err := os.WriteFile(p, []byte(p), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := renameNoReplace(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("renameNoReplace onto an existing file = %v, want ErrExist", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != dst {
		t.Fatal("existing file was replaced")
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != src {
		t.Fatal("file not moved")
	}
}
