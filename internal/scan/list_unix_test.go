//go:build unix

package scan

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// TestLongPath scans a tree deeper than PATH_MAX, which can only be built
// and read relative to open directories.
func TestLongPath(t *testing.T) {
	root := t.TempDir()
	name := strings.Repeat("d", 200)
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	const depth = 30 // 30 * 201 bytes > 4096
	for range depth {
		if err := unix.Mkdirat(fd, name, 0o755); err != nil {
			t.Fatal(err)
		}
		next, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		_ = unix.Close(fd)
		if err != nil {
			t.Fatal(err)
		}
		fd = next
	}
	f, err := unix.Openat(fd, "deep.bin", unix.O_CREAT|unix.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unix.Write(f, make([]byte, 1234)); err != nil {
		t.Fatal(err)
	}
	_ = unix.Close(f)
	_ = unix.Close(fd)
	t.Cleanup(func() { removeDeep(t, root, name, depth) })

	s, err := Start(root, 1, Options{Workers: 4})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	if p := s.Progress(); p.Errors != 0 || p.Files != 1 || p.Bytes != 1234 || p.Dirs != depth {
		t.Fatalf("progress = %+v, want the deep file and no errors", p)
	}
}

// removeDeep deletes what TestLongPath built, which os.RemoveAll may not
// manage on every system.
func removeDeep(t *testing.T, root, name string, depth int) {
	t.Helper()
	fds := []int{}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	for i := 0; err == nil && i < depth; i++ {
		fds = append(fds, fd)
		fd, err = unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	}
	if err == nil {
		_ = unix.Unlinkat(fd, "deep.bin", 0)
		_ = unix.Close(fd)
	}
	for _, fd := range slices.Backward(fds) {
		_ = unix.Unlinkat(fd, name, unix.AT_REMOVEDIR)
		_ = unix.Close(fd)
	}
}

// TestUnstatableEntries reads a directory that may be listed but whose
// entries may not be looked at: they are listed, and the directory is
// flagged instead of looking empty.
func TestUnstatableEntries(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may look at everything")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	write(t, filepath.Join(locked, "a.bin"), 10)
	if err := os.Mkdir(filepath.Join(locked, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	s, err := Start(root, 1, Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	rows := s.Tree.Rows(map[uint32]bool{0: true, child(t, s.Tree, 0, "locked"): true}, ModeSize, 10)
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		names = append(names, r.Name)
		if r.Name == "locked" && !r.Error {
			t.Errorf("locked not flagged: %+v", r)
		}
	}
	if got := strings.Join(names[1:], ","); got != "locked,a.bin,sub" {
		t.Errorf("rows = %s", got)
	}
}

func TestOpenLong(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	fd, err := openLong(path, 8) // forced into many pieces
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(fd) }()
	var a, b unix.Stat_t
	if err := unix.Fstat(fd, &a); err != nil {
		t.Fatal(err)
	}
	if err := unix.Stat(path, &b); err != nil {
		t.Fatal(err)
	}
	if a.Ino != b.Ino {
		t.Fatal("opened another directory")
	}
}

// TestDeniedByMode scans a folder its owner may not read (mode 000): it
// counts as denied, not just as an error.
func TestDeniedByMode(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may read everything")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	write(t, filepath.Join(locked, "a.bin"), 10)
	write(t, filepath.Join(root, "b.bin"), 20)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	s, err := Start(root, 1, Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	p := s.Progress()
	if p.Errors != 1 || p.Denied != 1 || p.Files != 1 {
		t.Fatalf("progress = %+v, want one denied folder and the readable file", p)
	}
	if got := s.DeniedPaths(5); len(got) != 1 || got[0] != locked {
		t.Fatalf("DeniedPaths = %v, want [%s]", got, locked)
	}
}
