package watch

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestWatchOverflow makes the notification buffer too small for one
// change: the watcher must report an overflow of the root, and go on.
func TestWatchOverflow(t *testing.T) {
	old := localBufSize
	localBufSize = 64
	t.Cleanup(func() { localBufSize = old })
	root := t.TempDir()
	w := startWatch(t, root)
	long := filepath.Join(root, strings.Repeat("x", 100)+".txt")
	if err := os.WriteFile(long, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, overflow := collect(t, w, 5*time.Second, func(_ map[string]bool, overflow bool) bool { return overflow })
	if !overflow || !got[root] {
		t.Fatalf("got %v, overflow %v; want an overflow of the root", got, overflow)
	}
	// Still watching: a short name fits.
	short := filepath.Join(root, "a")
	if err := os.WriteFile(short, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, _ = collect(t, w, 5*time.Second, func(got map[string]bool, _ bool) bool { return got[short] })
	if !got[short] {
		t.Fatalf("after the overflow, got %v; want %s", got, short)
	}
}

func TestParseNotify(t *testing.T) {
	// Two records, the second one truncated: only the first is read.
	rec := func(next uint32, name string) []byte {
		b := make([]byte, 12, 12+2*len(name))
		b[0], b[1] = byte(next), byte(next>>8)
		b[8] = byte(2 * len(name))
		for _, r := range name {
			b = append(b, byte(r), 0)
		}
		return b
	}
	buf := slices.Concat(rec(16, "ab"), rec(0, "a-much-longer-name")[:20])
	var got []string
	parseNotify(buf, `C:\r`, func(p string, _ bool) { got = append(got, p) })
	if len(got) != 1 || got[0] != `C:\r\ab` {
		t.Fatalf("got %v", got)
	}
	parseNotify([]byte{1, 2, 3}, `C:\r`, func(p string, _ bool) { t.Fatalf("parsed %s from garbage", p) })
}

// TestDeviceRemoval plays the device notifications of ejecting the drive:
// the watch lets go of the folder when asked, opens it again when the
// removal is vetoed, and stops when the drive is gone. Renaming a folder
// above the watched one shows whether the handle is open.
func TestDeviceRemoval(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "parent")
	root := filepath.Join(parent, "watched")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	w := startWatch(t, root)
	var ww *winWatch
	devices.mu.Lock()
	for _, x := range devices.watches {
		if x.w == w {
			ww = x
		}
	}
	devices.mu.Unlock()
	if ww == nil {
		t.Fatal("no device notification registered for a local folder")
	}
	moved := parent + "-moved"
	if err := os.Rename(parent, moved); err == nil {
		t.Fatal("renamed the parent of a watched folder; the handle is not open?")
	}

	// About to be removed: the handle is closed before device returns.
	if !ww.device(devRemoving) {
		t.Fatal("the watch did not let go of the folder in time")
	}
	if err := os.Rename(parent, moved); err != nil {
		t.Fatalf("the folder is still held after the removal query: %v", err)
	}
	if err := os.Rename(moved, parent); err != nil {
		t.Fatal(err)
	}

	// Vetoed: watching again, and the whole folder is reported changed.
	ww.device(devVetoed)
	got, overflow := collect(t, w, 5*time.Second, func(_ map[string]bool, overflow bool) bool { return overflow })
	if !overflow || !got[root] {
		t.Fatalf("after a veto: %v, overflow %v; want the root", got, overflow)
	}
	f := filepath.Join(root, "new.txt")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := collect(t, w, 5*time.Second, func(got map[string]bool, _ bool) bool { return got[f] }); !got[f] {
		t.Fatalf("after a veto, got %v; want %s", got, f)
	}

	// Removed: the watch stops and says why.
	if !ww.device(devRemoving) {
		t.Fatal("second removal query not acknowledged")
	}
	ww.device(devGone)
	select {
	case <-w.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the watch goes on after the drive was removed")
	}
	if !errors.Is(w.Err(), ErrDriveRemoved) {
		t.Fatalf("err = %v, want ErrDriveRemoved", w.Err())
	}
	// A late query after the watch stopped is answered at once.
	start := time.Now()
	if !ww.device(devRemoving) || time.Since(start) > time.Second {
		t.Fatal("a stopped watch held up the removal")
	}
}
