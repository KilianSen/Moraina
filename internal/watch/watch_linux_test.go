package watch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestNoWatchOnReusedFD adds a watch after Close closed the inotify
// descriptor and the next descriptor opened got its number: the watch
// must not land on that other descriptor.
func TestNoWatchOnReusedFD(t *testing.T) {
	root := t.TempDir()
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		t.Skipf("inotify: %v", err)
	}
	lw := &linuxWatch{w: newWatcher(root), fd: fd, wds: map[int]string{}, paths: map[string]int{}}
	if err := lw.setFile(os.NewFile(uintptr(fd), "inotify")); err != nil {
		t.Fatal(err)
	}
	if err := lw.addWatch(root); err != nil {
		t.Fatal(err)
	}
	_ = lw.file.Close() // what Close does, while parse may still run

	other, err := unix.InotifyInit1(unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(other) }()
	if other != fd {
		t.Skipf("the descriptor was not reused (%d, now %d)", fd, other)
	}
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := lw.addWatch(sub); err == nil {
		t.Error("addWatch on a closed watch succeeded")
	}
	lw.dropTree(root)
	// A fresh inotify instance hands out watch descriptor 1 first.
	wd, err := unix.InotifyAddWatch(other, root, unix.IN_CREATE)
	if err != nil {
		t.Fatal(err)
	}
	if wd != 1 {
		t.Fatalf("watch descriptor %d on a new inotify instance: the closed watch added to it", wd)
	}
}

// TestNewFolderOnOtherFS watches a folder on another filesystem than the
// root's (a scan that crossed a mount point): a folder created in it is
// watched too, so that a file created inside that is seen.
func TestNewFolderOnOtherFS(t *testing.T) {
	root := t.TempDir()
	other, err := os.MkdirTemp("/dev/shm", "diskvis-watch-")
	if err != nil {
		t.Skipf("no /dev/shm: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(other) })
	var a, b unix.Stat_t
	if unix.Stat(root, &a) != nil || unix.Stat(other, &b) != nil || a.Dev == b.Dev {
		t.Skip("/dev/shm is on the temp folder's filesystem")
	}
	w, err := Start(root, Options{Dirs: func() []string { return []string{root, other} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	sub := filepath.Join(other, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, _ := collect(t, w, 5*time.Second, func(got map[string]bool, _ bool) bool { return got[sub] }); !got[sub] {
		t.Fatalf("%s not reported: %v", sub, got)
	}
	f := filepath.Join(sub, "f.txt")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := collect(t, w, 2*time.Second, func(got map[string]bool, _ bool) bool { return got[f] }); !got[f] {
		t.Fatalf("a file in a new folder on another filesystem was not seen: %v", got)
	}
}
