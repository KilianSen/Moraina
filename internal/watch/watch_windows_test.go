package watch

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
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
	np := notifyParser{root: `C:\r`, add: func(p string, _ bool) { got = append(got, p) }}
	np.parse(buf)
	if len(got) != 1 || got[0] != `C:\r\ab` {
		t.Fatalf("got %v", got)
	}
	np = notifyParser{root: `C:\r`, add: func(p string, _ bool) { t.Fatalf("parsed %s from garbage", p) }}
	np.parse([]byte{1, 2, 3})
}

// A rename comes as two records in a row, the old name and the new: it is
// reported as one. An old name without its new name is a plain change.
func TestParseNotifyRename(t *testing.T) {
	type r struct {
		action uint32
		name   string
	}
	var buf []byte
	for i, x := range []r{
		{fileActionRenamedOldName, "ab"},
		{fileActionRenamedNewName, "cd"},
		{fileActionAdded, "ef"},
		{fileActionRenamedOldName, "gh"}, // no new name follows
		{fileActionRemoved, "ij"},
		{fileActionAdded, `x\ij`}, // moved
		{fileActionRemoved, "kl"},
		{fileActionAdded, `x\mn`}, // another name: not a move
	} {
		b := make([]byte, 12, 12+2*len(x.name))
		b[4], b[8] = byte(x.action), byte(2*len(x.name))
		for _, c := range x.name {
			b = append(b, byte(c), 0)
		}
		if i < 7 {
			b[0] = byte(len(b))
		}
		buf = append(buf, b...)
	}
	var changed, renamed []string
	np := notifyParser{
		root: `C:\r`, add: func(p string, _ bool) { changed = append(changed, p) },
		rename: func(from, to string) { renamed = append(renamed, from+">"+to) },
	}
	// In two reads: a rename may be split between them.
	np.parse(buf[:16])
	np.parse(buf[16:])
	if want := []string{`C:\r\ab>C:\r\cd`, `C:\r\ij>C:\r\x\ij`}; !slices.Equal(renamed, want) {
		t.Errorf("renamed %v, want %v", renamed, want)
	}
	if want := []string{`C:\r\ab`, `C:\r\cd`, `C:\r\ef`, `C:\r\gh`, `C:\r\ij`, `C:\r\x\ij`, `C:\r\kl`, `C:\r\x\mn`}; !slices.Equal(changed, want) {
		t.Errorf("changed %v, want %v", changed, want)
	}
}

// Renaming the watched folder itself (which FILE_SHARE_DELETE allows)
// stops the watch with ErrMoved: the paths below it are no longer the
// scan's. Renaming a folder above it is refused while it is watched.
func TestWatchRootRenamed(t *testing.T) {
	old := rootCheck
	rootCheck = 20
	t.Cleanup(func() { rootCheck = old })
	parent := t.TempDir()
	root := filepath.Join(parent, "a", "watched")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	w := startWatch(t, root)
	if err := os.Rename(filepath.Join(parent, "a"), filepath.Join(parent, "b")); err == nil {
		t.Log("a folder above the watched one could be renamed") // not on NTFS so far
		if err := os.Rename(filepath.Join(parent, "b"), filepath.Join(parent, "a")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(root, root+"2"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the watch goes on after its folder was renamed")
	}
	if err := w.Err(); !errors.Is(err, ErrMoved) || !strings.Contains(err.Error(), "watched2") {
		t.Fatalf("Err = %v, want ErrMoved naming the new path", err)
	}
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
	ww := registered(t, w)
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

// TestCloseAfterDriveGone closes a watch whose loop stopped on its own
// (the drive was removed): its stop event is closed then, and Close must
// not signal whatever event the system handed that handle value to next.
func TestCloseAfterDriveGone(t *testing.T) {
	root := t.TempDir()
	w := startWatch(t, root)
	ww := registered(t, w)
	stopEv := ww.stopEv
	ww.device(devGone)
	select {
	case <-w.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the watch goes on after the drive was removed")
	}
	// Handle values are reused at once: take events until one has the
	// value of the closed stop event.
	var mine []windows.Handle
	t.Cleanup(func() {
		for _, h := range mine {
			_ = windows.CloseHandle(h)
		}
	})
	reused := windows.Handle(0)
	for range 256 {
		h, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		mine = append(mine, h)
		if h == stopEv {
			reused = h
			break
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if reused == 0 {
		t.Skip("the stop event's handle value was not handed out again")
	}
	if r, _ := windows.WaitForSingleObject(reused, 0); r == windows.WAIT_OBJECT_0 {
		t.Fatal("Close signalled an event it does not own (the stop event was closed)")
	}
}

// TestRemovalQueryWhileStopping answers a removal query when the watch
// stops instead of handling it: the query must not wait deviceWait.
func TestRemovalQueryWhileStopping(t *testing.T) {
	ww := &winWatch{}
	for _, h := range []*windows.Handle{&ww.stopEv, &ww.devEv, &ww.ackEv} {
		var err error
		if *h, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
			t.Fatal(err)
		}
	}
	answered := make(chan bool, 1)
	go func() { answered <- ww.device(devRemoving) }()
	// The query was handed over; the loop stops without taking it.
	if r, err := windows.WaitForSingleObject(ww.devEv, 5000); err != nil || r != windows.WAIT_OBJECT_0 {
		t.Fatalf("no device event: %v %v", r, err)
	}
	start := time.Now()
	ww.close()
	select {
	case ok := <-answered:
		if !ok {
			t.Error("the removal query was refused")
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("the removal query waited %v for a watch that stopped", d)
		}
	case <-time.After(deviceWait + time.Second):
		t.Fatal("the removal query was not answered")
	}
}

// registered returns the device registration of w's watch.
func registered(t *testing.T, w *Watcher) *winWatch {
	t.Helper()
	devices.mu.Lock()
	defer devices.mu.Unlock()
	for _, x := range devices.watches {
		if x.w == w {
			return x
		}
	}
	t.Fatal("no device notification registered for a local folder")
	return nil
}

// TestWatchAttributes: a change of attributes alone (here the hidden flag;
// dehydrating a cloud file or compressing one is the same notification)
// is reported.
func TestWatchAttributes(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "a.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := startWatch(t, root)
	p, err := windows.UTF16PtrFromString(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_HIDDEN); err != nil {
		t.Fatal(err)
	}
	got, _ := collect(t, w, 5*time.Second, func(got map[string]bool, _ bool) bool { return got[f] })
	if !got[f] {
		t.Fatalf("got %v; want %s", got, f)
	}
}
