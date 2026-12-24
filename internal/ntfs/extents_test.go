package ntfs

import (
	"bytes"
	"context"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func readTableRuns(t testing.TB, name string) (*Volume, *Table) {
	t.Helper()
	v, err := Open(bytes.NewReader(image(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	tab, err := v.ReadTableRuns(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return v, tab
}

// TestExtents checks the runs of every file of the images: they add up
// to the clusters the file has allocated, no cluster belongs to two
// files, and $MFT's runs are those Open found.
func TestExtents(t *testing.T) {
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			v, tab := readTableRuns(t, name)
			if !tab.HasRuns() {
				t.Fatal("HasRuns is false")
			}
			cs := int64(v.ClusterSize)
			var runs []Run
			for path, w := range walk(tab) {
				f := w.f
				if f.IsDir() || f.IsLink() {
					continue
				}
				got, err := tab.Extents(w.rec, false, runs[:0])
				if err != nil {
					t.Errorf("%s: %v", path, err)
					continue
				}
				var clusters int64
				for _, r := range got {
					clusters += r.Length
				}
				want := f.Total
				if f.Resident() {
					want = 0
				}
				if clusters*cs != want {
					t.Errorf("%s: runs take %d bytes, the file %d (alloc %d, sparse %v, resident %v)",
						path, clusters*cs, want, f.Alloc, f.Sparse(), f.Resident())
				}
				if path == "frag/a.bin" {
					// In c4k the file is in hundreds of pieces, its runlist
					// spread over extension records; the others have room
					// for it in fewer pieces.
					segs, _ := tab.segments(w.rec, nil)
					t.Logf("%s: %d runs in %d segments", path, len(got), len(segs))
					if name == "c4k" && (len(got) < 100 || len(segs) < 2) {
						t.Errorf("%s: %d runs in %d segments, want a file fragmented over extension records", path, len(got), len(segs))
					}
				}
			}

			// Every data stream of every record, metafiles too: no overlap.
			type owned struct {
				Run
				rec uint32
			}
			var all []owned
			for rec := range tab.Files {
				if !tab.Files[rec].InUse() {
					continue
				}
				got, err := tab.Extents(uint32(rec), true, nil)
				if err != nil {
					t.Errorf("record %d: %v", rec, err)
				}
				for _, r := range got {
					all = append(all, owned{r, uint32(rec)})
				}
			}
			slices.SortFunc(all, func(a, b owned) int { return cmpI64(a.LCN, b.LCN) })
			for i := 1; i < len(all); i++ {
				if p := all[i-1]; p.LCN+p.Length > all[i].LCN {
					t.Errorf("records %d and %d overlap: %+v and %+v", p.rec, all[i].rec, p.Run, all[i].Run)
				}
			}

			var mft []Run
			for _, r := range v.runs {
				if r.lcn >= 0 {
					mft = append(mft, Run{r.lcn, r.length})
				}
			}
			got, err := tab.Extents(0, false, nil)
			if err != nil || !slices.Equal(got, mft) {
				t.Errorf("$MFT: %v %v, Open found %v", got, err, mft)
			}
		})
	}
}

// TestExtentsFragmentedMFT: the fixtures grow the MFT into freed holes,
// so $MFT itself is in many runs, and the records past its first run
// still map.
func TestExtentsFragmentedMFT(t *testing.T) {
	v, tab := readTableRuns(t, "c512")
	got, err := tab.Extents(0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("$MFT in %d runs", len(got))
	if len(got) < 2 {
		t.Skip("the MFT of this image is in one piece")
	}
	var clusters int64
	for _, r := range got {
		clusters += r.Length
	}
	if clusters*int64(v.ClusterSize) < v.MFTSize {
		t.Errorf("$MFT runs cover %d of %d bytes", clusters*int64(v.ClusterSize), v.MFTSize)
	}
}

// TestExtentsWithoutRuns: a table read by ReadTable keeps no runs.
func TestExtentsWithoutRuns(t *testing.T) {
	_, tab := readTable(t, "c4k")
	if tab.HasRuns() {
		t.Error("HasRuns")
	}
	if got, err := tab.Extents(0, false, nil); err != nil || len(got) != 0 {
		t.Errorf("Extents: %v %v", got, err)
	}
}

// TestExtentsMissingSegment: a stream whose later segment is lost is an
// error, not a short list of runs.
func TestExtentsMissingSegment(t *testing.T) {
	tab := &Table{Files: make([]File, 2), segHead: make([]uint32, 2)}
	// Two clusters at 100, then a segment from VCN 5 (VCN 2-4 missing).
	if err := tab.addSegment(1, Segment{VCN: 0, Runs: []byte{0x11, 0x02, 0x64, 0x00}}); err != nil {
		t.Fatal(err)
	}
	if err := tab.addSegment(1, Segment{VCN: 5, Runs: []byte{0x11, 0x01, 0x10, 0x00}}); err != nil {
		t.Fatal(err)
	}
	dst := []Run{{1, 1}}
	got, err := tab.Extents(1, false, dst)
	if err == nil || len(got) != 1 {
		t.Errorf("got %v, %v; want an error and dst unchanged", got, err)
	}
	// With the gap filled the stream is complete, in VCN order whatever
	// order the segments came in.
	if err := tab.addSegment(1, Segment{VCN: 2, Runs: []byte{0x11, 0x03, 0x20, 0x00}}); err != nil {
		t.Fatal(err)
	}
	// A named stream is left out unless asked for.
	if err := tab.addSegment(1, Segment{VCN: 0, Runs: []byte{0x11, 0x01, 0x40, 0x00}, Stream: 7}); err != nil {
		t.Fatal(err)
	}
	got, err = tab.Extents(1, false, nil)
	if want := []Run{{100, 2}, {32, 3}, {16, 1}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v %v, want %v", got, err, want)
	}
	got, err = tab.Extents(1, true, nil)
	if err != nil || !slices.Equal(got, []Run{{100, 2}, {32, 3}, {16, 1}, {64, 1}}) {
		t.Errorf("with named: %v %v", got, err)
	}
}

// TestDirsLookup finds every path of the golden listings one folder at a
// time.
func TestDirsLookup(t *testing.T) {
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			_, tab := readTable(t, name)
			d := tab.Dirs()
			for path, g := range readGolden(t, name) {
				rec, ok := uint32(RootRecord), true
				for part := range strings.SplitSeq(path, "/") {
					if rec, ok = d.Lookup(rec, part); !ok {
						break
					}
				}
				if !ok || uint64(rec) != g.ino {
					t.Errorf("%s: record %d (%v), ntfs-3g inode %d", path, rec, ok, g.ino)
				}
			}
			if _, ok := d.Lookup(RootRecord, "no such file"); ok {
				t.Error("found a file that is not there")
			}
			if _, ok := d.Lookup(RootRecord, "NAMES"); ok {
				t.Error("Lookup ignored case")
			}
			if rec, ok := d.LookupFold(RootRecord, "NAMES"); !ok || !tab.Files[rec].IsDir() {
				t.Errorf("LookupFold: %d %v", rec, ok)
			}
			n := 0
			d.Each(RootRecord, func(string, uint32) { n++ })
			if n == 0 {
				t.Error("Each: the root has no entries")
			}
		})
	}
}

// TestRunsMemory logs what keeping the runlists costs per record, the
// figure extents.go and the disk map document.
func TestRunsMemory(t *testing.T) {
	v, err := Open(bytes.NewReader(image(t, "c512")))
	if err != nil {
		t.Fatal(err)
	}
	measure := func(read func() (*Table, error)) (uint64, *Table) {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		tab, err := read()
		if err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		return after.HeapAlloc - min(before.HeapAlloc, after.HeapAlloc), tab
	}
	plain, tab1 := measure(func() (*Table, error) { return v.ReadTable(context.Background(), nil) })
	withRuns, tab2 := measure(func() (*Table, error) { return v.ReadTableRuns(context.Background(), nil) })
	recs := float64(len(tab2.Files))
	withData := 0
	for rec := range tab2.Files {
		if tab2.segHead[rec] != 0 {
			withData++
		}
	}
	t.Logf("%d records, %d with runs: table %.0f B/record, runs %d B (%.1f B per file with runs + 4 per record)",
		len(tab2.Files), withData, float64(plain)/recs, len(tab2.runs), float64(len(tab2.runs))/float64(max(withData, 1)))
	_ = withRuns
	runtime.KeepAlive(tab1)
	if per := float64(len(tab2.runs)) / float64(max(withData, 1)); per > 24 {
		t.Errorf("%.1f bytes of runlist per file with data, more than documented", per)
	}
}
