package dupes

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// TestCloneOfNTFS: NTFS cannot share clusters between files, so a file
// there is no clone (and its extents are not even asked); on a ReFS temp
// folder (a Dev Drive) a file of its own gets a key that only it has.
func TestCloneOfNTFS(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a"), data(1, 256<<10))
	write(t, filepath.Join(dir, "b"), data(1, 256<<10))
	infoOf := func(name string) (cloneInfo, bool) {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		return cloneOf(f), onReFS(windows.Handle(f.Fd()))
	}
	a, refs := infoOf("a")
	b, _ := infoOf("b")
	switch {
	case !refs && (a != cloneInfo{} || b != cloneInfo{}):
		t.Errorf("NTFS files: %+v %+v", a, b)
	case refs && (a.key == 0 || a.key == b.key):
		t.Errorf("ReFS files of their own: %+v %+v", a, b)
	}
	t.Logf("ReFS %v: %+v %+v", refs, a, b)
}
