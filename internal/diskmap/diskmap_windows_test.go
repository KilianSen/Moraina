package diskmap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCountBits(t *testing.T) {
	b := []byte{0xFF, 0x0F, 0x00, 0x80, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x01}
	slow := func(from, to uint64) uint64 {
		var c uint64
		for i := from; i < to; i++ {
			c += uint64(b[i/8] >> (i % 8) & 1)
		}
		return c
	}
	for from := range uint64(len(b) * 8) {
		for to := from; to <= uint64(len(b)*8); to++ {
			if got, want := countBits(b, from, to), slow(from, to); got != want {
				t.Fatalf("[%d,%d): %d, want %d", from, to, got, want)
			}
		}
	}
}

func TestCountUsed(t *testing.T) {
	bm := &bitmap{bucket: 3 * 4096, used: make([]int64, 4), total: 12 * 4096}
	// clusters 0-11 in buckets of 3; bits: 1111 0000 1010
	countUsed(bm, []byte{0x0F, 0x05}, 0, 12, 3, 4096)
	want := []int64{3 * 4096, 1 * 4096, 1 * 4096, 1 * 4096}
	for i := range want {
		if bm.used[i] != want[i] {
			t.Errorf("bucket %d: %d, want %d", i, bm.used[i], want[i])
		}
	}
}

// TestAnalyzeTempDir maps a few files written for the test. Files of a
// few hundred bytes stay resident in the MFT and have no extents.
func TestAnalyzeTempDir(t *testing.T) {
	dir := t.TempDir()
	files := make([]File, 0, 4)
	for i, size := range []int{100, 64 << 10, 1 << 20} {
		p := filepath.Join(dir, string(rune('a'+i)))
		if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, File{ID: uint32(i + 1), Path: p})
	}
	files = append(files, File{ID: 9, Path: filepath.Join(dir, "missing")})
	m, err := Analyze(context.Background(), Input{Root: dir, Files: files})
	if errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	s := m.Summary()
	t.Logf("%+v", s)
	if s.Unreadable != 1 {
		t.Errorf("unreadable %d, want 1 (the missing file)", s.Unreadable)
	}
	if !m.Mapped(2) || !m.Mapped(3) {
		t.Errorf("the 64 KiB and 1 MiB files were not mapped")
	}
	if s.Total <= 0 || s.ClusterSize <= 0 || s.Root == "" {
		t.Errorf("geometry: %+v", s)
	}
	if s.HasBitmap && s.Used <= 0 {
		t.Errorf("bitmap without used space")
	}
	cells := m.Cells(4096)
	hl := m.Highlight([]uint32{3}, 4096)
	found := false
	for i := range hl {
		if hl[i] == 1 {
			found = true
			if c := Class(cells[i]); c != ClassFile && c != ClassFragmented && c != ClassMeta {
				t.Errorf("highlighted cell %d has class %d", i, c)
			}
		}
	}
	if !found {
		t.Error("no cell highlighted for the 1 MiB file")
	}
}

func TestAnalyzeCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m, err := Analyze(ctx, Input{Root: t.TempDir(), Files: []File{{ID: 1, Path: "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	if s := m.Summary(); !s.Cancelled || s.Unreadable != 0 || s.Resident != 0 {
		t.Errorf("%+v", s)
	}
}
