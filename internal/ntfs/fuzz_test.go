package ntfs

import (
	"bytes"
	"testing"
)

// seedRecords adds records of a test image as fuzzing seeds: the first
// few (metafiles), and some with many names, long runlists and reparse
// points from further in.
func seedRecords(f *testing.F) {
	img := image(f, "c4k")
	v, err := Open(bytes.NewReader(img))
	if err != nil {
		f.Fatal(err)
	}
	buf := make([]byte, v.MFTSize)
	if err := v.readVirtual(buf, 0); err != nil {
		f.Fatal(err)
	}
	rs := v.RecordSize
	for i := 0; i*rs < len(buf); i++ {
		if i < 24 || i%97 == 0 {
			f.Add(append([]byte(nil), buf[i*rs:(i+1)*rs]...))
		}
	}
}

// FuzzParseRecord checks that no record, however damaged, makes the
// parser panic, loop or report impossible sizes.
func FuzzParseRecord(f *testing.F) {
	seedRecords(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		var r Record
		if err := ParseRecord(append([]byte(nil), b...), 7, 4096, &r); err != nil {
			return
		}
		if r.Data.Size < 0 || r.Data.Alloc < 0 || r.Data.Total < 0 || r.Streams < 0 {
			t.Fatalf("negative size: %+v", r)
		}
		var tab Table
		tab.Files = make([]File, 16)
		tab.segHead = make([]uint32, 16) // keep the runlists, as ReadTableRuns does
		for i := range tab.Files {
			tab.Files[i].first = -1
		}
		if err := tab.add(&r); err != nil {
			t.Fatal(err)
		}
		tab.Names(7, func(NameRef) {})
		for rec := range uint32(16) {
			runs, _ := tab.Extents(rec, true, nil)
			for _, x := range runs {
				if x.LCN < 0 || x.Length <= 0 {
					t.Fatalf("record %d: run %+v", rec, x)
				}
			}
		}
	})
}

// FuzzRuns checks the runlist decoder.
func FuzzRuns(f *testing.F) {
	f.Add([]byte{0x21, 0x10, 0x00, 0x01, 0x11, 0x05, 0xFF, 0x01, 0x08, 0x00})
	f.Add([]byte{0x31, 0x01, 0xFF, 0xFF, 0x7F, 0x00})
	f.Add(append(append(run8(1<<47, 1), run8(1<<47, 0)...), 0))
	f.Add(append(run8(1<<48, 1), 0))
	f.Add(append(run8(maxClusters-1, 1), 0))
	f.Fuzz(func(t *testing.T, b []byte) {
		runs, err := decodeRuns(b, 0)
		if err != nil {
			return
		}
		vcn := int64(0)
		for _, r := range runs {
			if r.vcn != vcn || r.length <= 0 || r.lcn < -1 {
				t.Fatalf("bad run %+v", r)
			}
			// Byte offsets at the largest cluster size must not wrap.
			if r.vcn+r.length > maxClusters || r.lcn+r.length > maxClusters {
				t.Fatalf("run %+v past cluster %d", r, maxClusters)
			}
			vcn += r.length
		}
		_ = allocatedClusters(b)
	})
}

// FuzzVolume damages the start of a test image (boot sector and the
// first MFT records) and reads it: errors are fine, panics are not.
func FuzzVolume(f *testing.F) {
	img := image(f, "c64k")
	v, err := Open(bytes.NewReader(img))
	if err != nil {
		f.Fatal(err)
	}
	mftOff := v.runs[0].lcn * int64(v.ClusterSize)
	f.Add(uint16(0x40), byte(0xF0), uint32(0))
	f.Add(uint16(0x30), byte(0x07), uint32(0))
	f.Add(uint16(0), byte(0), uint32(0x1C8))
	f.Fuzz(func(t *testing.T, bootOff uint16, val byte, mftDelta uint32) {
		r := &patched{r: bytes.NewReader(img), at: map[int64]byte{
			int64(bootOff % 512):                            val,
			mftOff + int64(mftDelta)%int64(16*v.RecordSize): img[mftOff+int64(mftDelta)%int64(16*v.RecordSize)] ^ val,
		}}
		v, err := Open(r)
		if err != nil {
			return
		}
		_, _ = v.ReadTable(t.Context(), nil)
	})
}

// FuzzMFTRecord0 opens and reads a tiny volume whose $MFT record states
// any size and runlist: the values that wrap offsets or claim huge tables
// need several exact bytes, which FuzzVolume's one-byte changes do not
// find.
func FuzzMFTRecord0(f *testing.F) {
	f.Add(int64(16*1024), append(append(run8(1<<47, 1), run8(1<<47, 0)...), run8(16, 0)...))
	f.Add(int64(16*1024), append(run8(1<<48, 1), run8(16, 0)...))
	f.Add(int64(512), run8(1, 1))
	f.Add(int64(maxRecords)*1024, append([]byte{0x08}, le.AppendUint64(nil, 1<<16)...))
	f.Add(int64(maxRecords)*1024, run8(1<<16, 1))
	f.Add(int64(64*1024), run8(1, 1))
	f.Fuzz(func(t *testing.T, size int64, runs []byte) {
		if len(runs) > 512 {
			return
		}
		v, err := Open(bytes.NewReader(synthVolume(size, runs)))
		if err != nil {
			return
		}
		if v.Records() > 4*synthCluster/uint64(v.RecordSize) {
			t.Fatalf("accepted %d records on a 256 KiB volume", v.Records())
		}
		tab, err := v.ReadTable(t.Context(), nil)
		if err != nil {
			return
		}
		tab.Dirs().Lookup(RootRecord, "x")
	})
}

// patched reads r with some bytes replaced.
type patched struct {
	r  *bytes.Reader
	at map[int64]byte
}

func (p *patched) ReadAt(b []byte, off int64) (int, error) {
	n, err := p.r.ReadAt(b, off)
	for o, v := range p.at {
		if o >= off && o < off+int64(n) {
			b[o-off] = v
		}
	}
	return n, err
}
