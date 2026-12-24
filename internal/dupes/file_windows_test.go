package dupes

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"diskvis/internal/scan"
)

// TestOpenLooksFirst opens candidates that are not what the scan saw, or
// whose data is not on this disk: none is opened for reading.
func TestOpenLooksFirst(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	write(t, target, data(1, 4096))
	try := func(name string, want error) {
		t.Helper()
		o, err := open(&state{f: scan.DupFile{Path: filepath.Join(root, name), Size: 4096}})
		if err == nil {
			_ = o.file.Close()
		}
		if !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", name, err, want)
		}
	}

	// A folder now.
	if err := os.Mkdir(filepath.Join(root, "dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	try("dir", errChanged)

	// Marked offline (moved to tape, a placeholder): its attributes say so.
	off := filepath.Join(root, "offline")
	write(t, off, data(1, 4096))
	p, err := windows.UTF16PtrFromString(off)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_OFFLINE); err != nil {
		t.Fatal(err)
	}
	try("offline", errOffline)

	// A symlink to a file of the same size (needs developer mode or admin).
	if err := os.Symlink(target, filepath.Join(root, "link")); err == nil {
		try("link", errChanged)
	} else {
		t.Logf("no symlink: %v", err)
	}
	try("target", nil)
}
