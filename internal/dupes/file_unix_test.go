//go:build !windows

package dupes

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"moraina/internal/scan"
)

// TestOpenNotRegular opens candidates that became a FIFO or a symlink
// since the scan: neither is read (a FIFO would block for good, a link
// leads elsewhere); both count as changed.
func TestOpenNotRegular(t *testing.T) {
	root := t.TempDir()
	fifo := filepath.Join(root, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	target := filepath.Join(root, "target")
	write(t, target, data(1, 4096))
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path string
		size int64
	}{{fifo, 0}, {link, 4096}} {
		done := make(chan error, 1)
		go func() {
			o, err := open(&state{f: scan.DupFile{Path: c.path, Size: c.size}})
			if err == nil {
				_ = o.file.Close()
			}
			done <- err
		}()
		select {
		case err := <-done:
			if !errors.Is(err, errChanged) {
				t.Errorf("%s: err = %v, want errChanged", filepath.Base(c.path), err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: open blocked", filepath.Base(c.path))
		}
	}
}
