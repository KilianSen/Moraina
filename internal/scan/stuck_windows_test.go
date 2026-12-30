package scan

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A call left behind that blocks in synchronous I/O is cancelled
// (CancelSynchronousIo on its thread): it returns without the I/O ever
// completing, and is no longer counted.
func TestStuckCallCancelled(t *testing.T) {
	var r, w windows.Handle
	if err := windows.CreatePipe(&r, &w, nil, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = windows.CloseHandle(r)
		_ = windows.CloseHandle(w)
	})
	oldEvery := cancelEvery
	cancelEvery = 10 * time.Millisecond
	t.Cleanup(func() { cancelEvery = oldEvery })

	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "share"), 0o700); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	aborted := make(chan error, 1)
	hang := func(path string, v *volInfo) ([]entry, error) {
		if filepath.Base(path) == "share" {
			close(entered)
			var buf [1]byte
			var n uint32
			err := windows.ReadFile(r, buf[:], &n, nil) // blocks: nothing is written
			aborted <- err
			return nil, err
		}
		return listDirStd(path, v)
	}
	s, err := Start(root, 1, Options{Workers: 2, list: hang})
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	s.Cancel()
	select {
	case err := <-aborted:
		if !errors.Is(err, windows.ERROR_OPERATION_ABORTED) {
			t.Fatalf("read returned %v, want ERROR_OPERATION_ABORTED", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the blocked read was not cancelled")
	}
	<-s.Idle()
	waitStuck(t, s.stuckKey, 0)
}

func TestStuckKeyWindows(t *testing.T) {
	for path, want := range map[string]string{
		`C:\Users\x`:         "c:",
		`\\Server\Share\dir`: `\\server\share`,
	} {
		if got := stuckKey(path, 0); got != want {
			t.Errorf("stuckKey(%q) = %q, want %q", path, got, want)
		}
	}
	if got := volumeName(`\\server\share`, ""); got != `\\server\share` {
		t.Errorf("volumeName = %q", got)
	}
	if got := volumeName("c:", ""); got != `C:\` {
		t.Errorf("volumeName = %q", got)
	}
}
