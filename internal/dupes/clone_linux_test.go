package dupes

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// fiemapReply builds a FIEMAP reply of the given extents (logical,
// physical, length, flags).
func fiemapReply(ext [][4]uint64) ([]byte, uint32) {
	buf := make([]byte, fiemapHeader+fiemapExtSize*len(ext))
	le := binary.NativeEndian
	for i, e := range ext {
		b := buf[fiemapHeader+fiemapExtSize*i:]
		le.PutUint64(b[0:], e[0])
		le.PutUint64(b[8:], e[1])
		le.PutUint64(b[16:], e[2])
		le.PutUint32(b[40:], uint32(e[3]))
	}
	return buf, uint32(len(ext))
}

func TestShareScan(t *testing.T) {
	scanOf := func(ext [][4]uint64) cloneInfo {
		s := newShareScan()
		buf, n := fiemapReply(ext)
		if !s.batch(buf, n) {
			t.Fatal("last extent not seen")
		}
		return s.info()
	}
	reflink := [][4]uint64{{0, 1 << 20, 4096, fiemapExtentShared}, {4096, 8 << 20, 4096, fiemapExtentShared | fiemapExtentLast}}
	a, b := scanOf(reflink), scanOf(reflink)
	if a.key == 0 || a != b || !a.shares {
		t.Errorf("reflinked copies: %+v %+v", a, b)
	}
	partial := scanOf([][4]uint64{{0, 1 << 20, 4096, fiemapExtentShared}, {4096, 9 << 20, 4096, fiemapExtentLast}})
	if partial.key != 0 || !partial.shares {
		t.Errorf("partly shared: %+v", partial)
	}
	plain := scanOf([][4]uint64{{0, 1 << 20, 8192, fiemapExtentLast}})
	if plain != (cloneInfo{}) {
		t.Errorf("not shared: %+v", plain)
	}
}

// TestCloneOfPlainFile: a file of its own on this filesystem (ext4 has no
// reflinks) shares nothing.
func TestCloneOfPlainFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, make([]byte, 64<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	_ = f.Sync()
	if c := cloneOf(f); c.key != 0 {
		t.Errorf("plain file: %+v", c)
	}
}
