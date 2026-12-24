package diskmap

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"diskvis/internal/ntfs"
)

func TestMerge(t *testing.T) {
	got := merge([]Extent{
		{Offset: 0, Length: 10},
		{Offset: 10, Length: 5}, // contiguous: one fragment
		{Offset: 20, Length: 0}, // empty: dropped
		{Offset: 30, Length: 5},
		{Offset: 35, Length: 5, Shared: true}, // contiguous but shared: kept apart
	})
	want := []Extent{{Offset: 0, Length: 15}, {Offset: 30, Length: 5}, {Offset: 35, Length: 5, Shared: true}}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := merge(nil); len(got) != 0 {
		t.Errorf("nil: %v", got)
	}
}

// testMap builds a map of a 1000-byte volume in 100 buckets of 10 bytes,
// without asking the OS.
func testMap(t *testing.T, withBitmap bool) *Map {
	t.Helper()
	recs := []fileRec{
		{id: 1, path: "a", frags: 1, first: 0, count: 1, bytes: 100},                    // 0-100
		{id: 2, path: "b", frags: 2, first: 1, count: 2, bytes: 100},                    // 200-250, 600-650
		{id: NoNode, path: "$MFT", meta: true, frags: 1, first: 3, count: 1, bytes: 50}, // 900-950
	}
	extents := []Extent{
		{Offset: 0, Length: 100},
		{Offset: 600, Length: 50},
		{Offset: 200, Length: 50},
		{Offset: 900, Length: 50},
	}
	var bm *bitmap
	if withBitmap {
		bm = &bitmap{bucket: 10, used: make([]int64, 100), total: 1000}
		for b := range 100 {
			if b < 10 || (b >= 20 && b < 25) || (b >= 60 && b < 65) || (b >= 90 && b < 95) || b == 50 {
				bm.used[b] = 10 // b == 50: used by a file outside the scan
			}
		}
	}
	m := build(geometry{total: 1000, clusterSize: 10}, bm, recs, extents, nil)
	if m.n != 100 && withBitmap {
		t.Fatalf("buckets: %d", m.n)
	}
	return m
}

func TestCellsWithBitmap(t *testing.T) {
	m := testMap(t, true)
	cells := m.Cells(10) // 100 bytes per cell
	want := []Class{ClassFile, ClassFree, ClassFragmented, ClassFree, ClassFree, ClassUsed, ClassFragmented, ClassFree, ClassFree, ClassMeta}
	for i, c := range cells {
		if Class(c) != want[i] {
			t.Errorf("cell %d: %d, want %d", i, c, want[i])
		}
	}
	if m.summary.Used != 260 {
		t.Errorf("used %d", m.summary.Used)
	}
}

func TestCellsWithoutBitmap(t *testing.T) {
	m := testMap(t, false)
	cells := m.Cells(10)
	if Class(cells[1]) != ClassUnknown || Class(cells[5]) != ClassUnknown {
		t.Errorf("cells without bitmap: %v", cells)
	}
	if Class(cells[0]) != ClassFile {
		t.Errorf("cell 0: %d", cells[0])
	}
}

func TestCellsClamped(t *testing.T) {
	m := testMap(t, true)
	if n := len(m.Cells(1 << 20)); n != 100 {
		t.Errorf("more cells than buckets: %d", n)
	}
	if n := len(m.Cells(0)); n != 1 {
		t.Errorf("zero cells: %d", n)
	}
	if c := Class(m.Cells(1)[0]); c != ClassMeta {
		t.Errorf("one cell: %d", c)
	}
}

func TestCellFiles(t *testing.T) {
	m := testMap(t, true)
	files, total := m.CellFiles(2, 10, 10, nil)
	if total != 1 || files[0].ID != 2 || files[0].InCell != 50 || files[0].Fragments != 2 {
		t.Errorf("cell 2: %+v (%d)", files, total)
	}
	// A cell spanning everything: biggest share first.
	files, total = m.CellFiles(0, 1, 2, nil)
	if total != 3 || len(files) != 2 || files[0].ID != 1 || files[1].ID != 2 {
		t.Errorf("whole volume: %+v (%d)", files, total)
	}
	if files, total := m.CellFiles(4, 10, 10, nil); total != 0 || len(files) != 0 {
		t.Errorf("empty cell: %+v", files)
	}
}

func TestCellFilesExtentStartsBefore(t *testing.T) {
	m := testMap(t, true)
	// Cell 41 of 100 is bytes 410-420; none. Cell 5 (50-60) lies inside
	// file a's extent 0-100, which starts before it.
	files, _ := m.CellFiles(5, 100, 10, nil)
	if len(files) != 1 || files[0].ID != 1 || files[0].InCell != 10 {
		t.Errorf("got %+v", files)
	}
}

func TestHighlight(t *testing.T) {
	m := testMap(t, true)
	got := m.Highlight([]uint32{2}, 10)
	want := []byte{0, 0, 1, 0, 0, 0, 1, 0, 0, 0}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := m.Highlight([]uint32{99}, 10); slices.Contains(got, 1) {
		t.Errorf("unknown id: %v", got)
	}
	// Uneven division: 100 buckets in 7 cells.
	got = m.Highlight([]uint32{1}, 7)
	if got[0] != 1 || slices.Contains(got[1:], 1) {
		t.Errorf("7 cells: %v", got)
	}
}

func TestCellOf(t *testing.T) {
	for _, tc := range []struct{ fine, n int }{{100, 7}, {100, 100}, {32768, 1000}, {5, 3}, {1, 1}} {
		for b := range tc.fine {
			c := cellOf(b, tc.fine, tc.n)
			lo, hi := c*tc.fine/tc.n, (c+1)*tc.fine/tc.n
			if b < lo || b >= hi {
				t.Fatalf("fine %d n %d: bucket %d in cell %d [%d,%d)", tc.fine, tc.n, b, c, lo, hi)
			}
		}
	}
}

func TestMostFragmented(t *testing.T) {
	m := testMap(t, true)
	got := m.MostFragmented(10, nil)
	if len(got) != 1 || got[0].ID != 2 || got[0].Fragments != 2 || got[0].Path != "b" {
		t.Errorf("got %+v", got)
	}
	if !m.Mapped(1) || m.Mapped(3) {
		t.Error("Mapped")
	}
}

func TestCellBytes(t *testing.T) {
	m := testMap(t, true)
	if lo, hi := m.CellBytes(9, 10); lo != 900 || hi != 1000 {
		t.Errorf("cell 9: %d-%d", lo, hi)
	}
}

// TestNoDataNotAsked: files the scan found inline or all holes (NoData)
// count as resident without being opened, as files with less than a
// cluster allocated do; a further hard link (nothing allocated, not
// NoData) is asked.
func TestNoDataNotAsked(t *testing.T) {
	geo := geometry{root: "/", clusterSize: 4096, total: 1 << 30}
	files := []File{
		{ID: 1, Path: "\x00no such file: inline", NoData: true},
		{ID: 2, Path: "\x00no such file: link"},
	}
	results, err := readExtents(context.Background(), files, geo, Input{}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if r := results[0]; !r.read || !errors.Is(r.err, errNoExtents) {
		t.Errorf("NoData file: %+v, want resident without asking", r)
	}
	if r := results[1]; !r.read || r.err == nil || errors.Is(r.err, errNoExtents) {
		t.Errorf("hard link: %+v, want asked (and failing: no such file)", r)
	}
}

// TestExtentsPastTheEnd: an extent beyond the volume's size (Btrfs
// logical addresses, a damaged record) does not stretch the map; it is
// left off it.
func TestExtentsPastTheEnd(t *testing.T) {
	recs := []fileRec{
		{id: 1, frags: 1, first: 0, count: 1, bytes: 100},
		{id: 2, frags: 1, first: 1, count: 1, bytes: 100},
	}
	extents := []Extent{{Offset: 0, Length: 100}, {Offset: 1 << 40, Length: 100}}
	m := build(geometry{total: 1000, clusterSize: 10}, nil, recs, extents, nil)
	if m.summary.Total != 1000 {
		t.Errorf("total %d, want the volume's 1000", m.summary.Total)
	}
	if c := Class(m.Cells(10)[0]); c != ClassFile {
		t.Errorf("cell 0: %d", c)
	}
	hl := m.Highlight([]uint32{2}, 10)
	if slices.Contains(hl, 1) {
		t.Errorf("the extent past the end lit %v", hl)
	}
	// Without a known size, the extents tell how far the map goes.
	if m := build(geometry{clusterSize: 10}, nil, recs[:1], extents[:1], nil); m.summary.Total != 100 {
		t.Errorf("unknown size: total %d", m.summary.Total)
	}
}

func TestNoMapReason(t *testing.T) {
	for fs, want := range map[string]bool{"Btrfs": true, "btrfs": true, "ext4": false, "NTFS": false, "XFS": false} {
		if got := noMapReason(fs) != ""; got != want {
			t.Errorf("%s: %v, want %v", fs, got, want)
		}
	}
}

// TestKeep: files left out by keep (gone from the tree since the
// analysis) are not listed, nor counted.
func TestKeep(t *testing.T) {
	m := testMap(t, true)
	notB := func(id uint32) bool { return id != 2 }
	files, total := m.CellFiles(0, 1, 10, notB)
	if total != 2 || len(files) != 2 || slices.ContainsFunc(files, func(f CellFile) bool { return f.ID == 2 }) {
		t.Errorf("cell files without b: %+v (%d)", files, total)
	}
	if got := m.MostFragmented(10, notB); len(got) != 0 {
		t.Errorf("most fragmented without b: %+v", got)
	}
}

// TestBucketsMatchCellBytes: the ranges the view works out from Buckets
// are those CellBytes gives, cells of uneven width included.
func TestBucketsMatchCellBytes(t *testing.T) {
	m := testMap(t, true)
	buckets, bucket := m.Buckets()
	for _, n := range []int{1, 3, 7, 10, 33, 100} {
		for i := range n {
			lo, hi := m.CellBytes(i, n)
			wantLo := int64(i*buckets/n) * bucket
			wantHi := min(int64((i+1)*buckets/n)*bucket, m.summary.Total)
			if lo != wantLo || hi != wantHi {
				t.Errorf("cell %d of %d: [%d,%d), from Buckets [%d,%d)", i, n, lo, hi, wantLo, wantHi)
			}
		}
	}
}

// TestNegativeExtents: an extent with a negative offset (a FIEMAP physical
// position of 2^63 or more, a wrapped LCN product) is dropped, and the
// bucket and cell code does not index below 0 if one gets through.
func TestNegativeExtents(t *testing.T) {
	got := merge([]Extent{{Offset: -4096, Length: 4096}, {Offset: 0, Length: 10}, {Offset: math.MaxInt64 - 5, Length: 10}})
	if want := []Extent{{Offset: 0, Length: 10}}; !slices.Equal(got, want) {
		t.Errorf("merge kept %v", got)
	}
	recs := []fileRec{{id: 1, frags: 1, first: 0, count: 1, bytes: 100}}
	extents := []Extent{{Offset: -50, Length: 100}}
	m := build(geometry{total: 1000, clusterSize: 10}, nil, recs, extents, nil)
	_ = m.Cells(10)
	hl := m.Highlight([]uint32{1}, 10)
	if hl[0] != 1 || slices.Contains(hl[1:], 1) {
		t.Errorf("highlight of an extent starting before 0: %v", hl)
	}
	m.markCells(hl, -200, -100) // wholly before the map: nothing, no panic
}

// TestRunExtent: runs whose byte offset or length does not fit an int64
// (LCNs are bounded at 2^48 clusters; with 64 KiB clusters the product
// wraps) are refused before the past-the-end check could be fooled.
func TestRunExtent(t *testing.T) {
	const cs = 64 << 10
	for _, c := range []struct {
		r     ntfs.Run
		total int64
		ok    bool
	}{
		{ntfs.Run{LCN: 10, Length: 2}, 1 << 30, true},
		{ntfs.Run{LCN: 1 << 47, Length: 16}, 1 << 30, false}, // 2^47 * 2^16 = 2^63 wraps negative
		{ntfs.Run{LCN: 1 << 48, Length: 16}, 0, false},
		{ntfs.Run{LCN: 0, Length: 1 << 48}, 0, false},
		{ntfs.Run{LCN: -1, Length: 1}, 0, false},
		{ntfs.Run{LCN: 16383, Length: 2}, 1 << 30, false}, // past the end
		{ntfs.Run{LCN: 16383, Length: 1}, 1 << 30, true},
	} {
		e, ok := runExtent(c.r, cs, c.total)
		if ok != c.ok || (ok && (e.Offset != c.r.LCN*cs || e.Length != c.r.Length*cs)) {
			t.Errorf("runExtent(%+v) = %+v, %v; want ok %v", c.r, e, ok, c.ok)
		}
	}
}
