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

// TestFileID reads the 128-bit FileIdInfo identity: hard links of one file
// share it, two files do not, and on NTFS its lower half is the 64-bit
// file index (the layout of FILE_ID_INFO is read right).
func TestFileID(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	write(t, a, data(1, 4096))
	write(t, b, data(1, 4096))
	if err := os.Link(a, filepath.Join(root, "a2")); err != nil {
		t.Fatal(err)
	}
	idOf := func(p string) (identity, windows.ByHandleFileInformation) {
		t.Helper()
		f, err := openFile(p)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		var d windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &d); err != nil {
			t.Fatal(err)
		}
		info, err := statFile(f)
		if err != nil {
			t.Fatal(err)
		}
		return info.id, d
	}
	ia, da := idOf(a)
	ia2, _ := idOf(filepath.Join(root, "a2"))
	ib, _ := idOf(b)
	if !ia.ok || ia != ia2 || ia == ib {
		t.Errorf("identities: a %+v, link %+v, b %+v", ia, ia2, ib)
	}
	if ia.vol&0xFFFFFFFF != uint64(da.VolumeSerialNumber) {
		t.Errorf("volume serial %#x, BY_HANDLE says %#x", ia.vol, da.VolumeSerialNumber)
	}
	if index := uint64(da.FileIndexHigh)<<32 | uint64(da.FileIndexLow); ia.ino[1] == 0 && ia.ino[0] != index {
		t.Errorf("NTFS file ID %#x, file index %#x", ia.ino[0], index)
	}
}
