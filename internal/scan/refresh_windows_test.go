package scan

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/windows"
)

// A change notified under a short (8.3) name, as a program working through
// C:\PROGRA~1\... makes, is applied to the folder of the long name.
func TestRefreshShortName(t *testing.T) {
	root := t.TempDir()
	long := filepath.Join(root, "A Folder With A Long Name")
	write(t, filepath.Join(long, "old.bin"), 10)
	p, err := windows.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_PATH)
	n, err := windows.GetShortPathName(p, &buf[0], uint32(len(buf)))
	short := windows.UTF16ToString(buf[:n])
	if err != nil || filepath.Base(short) == filepath.Base(long) {
		t.Skipf("no short names on this volume (%q, %v)", short, err)
	}
	s := scanDone(t, root, Options{})
	write(t, filepath.Join(long, "new.bin"), 20)
	if _, err := s.Refresh([]Dirty{{Path: filepath.Join(short, "new.bin")}, {Path: short}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Tree.Lookup(filepath.Join(long, "new.bin")); !ok {
		t.Errorf("new.bin, notified as %s, not added", filepath.Join(short, "new.bin"))
	}
	sameAsRescan(t, s, Options{})
}

// After an MFT scan, whose sizes and times are the files' own, a directory
// entry that is behind (NTFS updates it only through the name a file is
// written by, and late for open files) does not replace them.
func TestRefreshStaleDirectoryEntry(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "log.txt"), 5000)
	write(t, filepath.Join(root, "other.txt"), 10)
	var stale atomic.Bool
	list := func(path string, v *volInfo) ([]entry, error) {
		out, err := listDir(path, v)
		for i := range out {
			if stale.Load() && out[i].name == "log.txt" {
				out[i].size, out[i].mtime = 100, out[i].mtime-3600
			}
		}
		return out, err
	}
	s := scanDone(t, root, Options{list: list})
	s.mft.active.Store(true) // as if read from the MFT
	stale.Store(true)
	write(t, filepath.Join(root, "new.txt"), 1)
	if _, err := s.Refresh([]Dirty{{Path: root}}); err != nil {
		t.Fatal(err)
	}
	id, _ := s.Tree.Lookup(filepath.Join(root, "log.txt"))
	if got := s.Tree.Get(id).Size(); got != 5000 {
		t.Errorf("log.txt: size %d after the refresh, want 5000 (the file's own)", got)
	}
}
