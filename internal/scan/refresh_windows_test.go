package scan

import (
	"path/filepath"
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
