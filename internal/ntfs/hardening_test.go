package ntfs

import (
	"bytes"
	"context"
	"testing"
	"time"
)

// synthCluster is the cluster size of synthVolume's images.
const synthCluster = 65536

// synthVolume builds a tiny volume: boot sector (512-byte sectors, 64 KiB
// clusters, 1 KiB records, MFT at cluster 1) and record 0 with an unnamed
// non-resident $DATA of the given size and runlist.
func synthVolume(mftSize int64, runs []byte) []byte {
	const cs = synthCluster
	img := make([]byte, 4*cs)
	copy(img[3:], "NTFS    ")
	le.PutUint16(img[0x0B:], 512)
	img[0x0D] = 0x80 // 128 sectors = 64 KiB
	le.PutUint64(img[0x28:], uint64(len(img)/512))
	le.PutUint64(img[0x30:], 1)
	img[0x40] = 0xF6 // 2^10
	img[510], img[511] = 0x55, 0xAA
	rec := img[cs : cs+1024]
	copy(rec, "FILE")
	le.PutUint16(rec[4:], 0x30) // update sequence array offset
	le.PutUint16(rec[6:], 3)    // and count
	le.PutUint16(rec[0x10:], 1)
	le.PutUint16(rec[0x14:], 0x38) // first attribute
	le.PutUint16(rec[0x16:], recInUse)
	a := rec[0x38:]
	alen := (0x40 + len(runs) + 1 + 7) &^ 7
	le.PutUint32(a[0:], attrData)
	le.PutUint32(a[4:], uint32(alen))
	a[8] = 1
	le.PutUint16(a[0x20:], 0x40)
	le.PutUint64(a[0x28:], uint64(mftSize))
	le.PutUint64(a[0x30:], uint64(mftSize))
	copy(a[0x40:], runs)
	le.PutUint32(a[alen:], attrEnd)
	le.PutUint32(rec[0x18:], uint32(0x38+alen+8))
	le.PutUint32(rec[0x1C:], 1024)
	fixup(rec)
	return img
}

// fixup applies the update sequence array of a 1 KiB record made by hand.
func fixup(rec []byte) {
	le.PutUint16(rec[0x30:], 0xABCD)
	for i := 1; i <= 2; i++ {
		copy(rec[0x30+2*i:], rec[i*512-2:i*512])
		le.PutUint16(rec[i*512-2:], 0xABCD)
	}
}

// run8 is a run with an 8-byte length and a 1-byte cluster delta.
func run8(length uint64, lcnDelta byte) []byte {
	b := []byte{0x18}
	b = le.AppendUint64(b, length)
	return append(b, lcnDelta)
}

// noPanic fails the test if fn panics or does not return within 3 s.
func noPanic(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		fn()
	}()
	select {
	case r := <-done:
		if r != nil {
			t.Fatalf("panic: %v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("still running after 3 s: endless loop")
	}
}

// openAndRead opens img and reads its table: errors are fine, a panic, a
// hang or an absurd allocation is not.
func openAndRead(t *testing.T, img []byte) {
	t.Helper()
	noPanic(t, func() {
		v, err := Open(bytes.NewReader(img))
		if err != nil {
			return
		}
		if v.Records() > uint64(len(img)/v.RecordSize) {
			t.Errorf("Open accepted an MFT of %d records on a %d-byte volume", v.Records(), len(img))
			return
		}
		tab, err := v.ReadTable(context.Background(), nil)
		if err != nil {
			return
		}
		tab.Dirs().Lookup(RootRecord, "x")
	})
}

// Two runs of 2^47 clusters wrapped the "runs cover the MFT" check on a
// 64 KiB cluster volume; the first read then sliced with a negative
// length, in ReadTable's reader goroutine.
func TestRunLengthsWrapNegative(t *testing.T) {
	runs := append(append(run8(1<<47, 1), run8(1<<47, 0)...), run8(16, 0)...)
	openAndRead(t, synthVolume(16*1024, runs))
}

// One run of 2^48 clusters * 64 KiB = 2^64 = 0 bytes: readVirtual made no
// progress, forever.
func TestRunLengthWrapsToZero(t *testing.T) {
	openAndRead(t, synthVolume(16*1024, append(run8(1<<48, 1), run8(16, 0)...)))
}

// An MFT smaller than one record: no records, and the first lookup under
// the root panicked.
func TestTinyMFT(t *testing.T) {
	openAndRead(t, synthVolume(512, run8(1, 1)))
	openAndRead(t, synthVolume(5*1024, run8(1, 1)))
}

// A claimed MFT of 2^31-1 records in one sparse run was accepted on a
// 256 KiB volume: ReadTable then allocated 111 GiB.
func TestHugeMFT(t *testing.T) {
	size := int64(maxRecords) * 1024
	sparse := append([]byte{0x08}, le.AppendUint64(nil, uint64(size/synthCluster+1))...)
	openAndRead(t, synthVolume(size, sparse))
	// The same with real clusters, past the end of the volume.
	openAndRead(t, synthVolume(size, run8(uint64(size/synthCluster+1), 1)))
	// And on a volume whose boot sector gives no size.
	img := synthVolume(size, run8(uint64(size/synthCluster+1), 1))
	le.PutUint64(img[0x28:], 0)
	openAndRead(t, img)
}

// The read of a huge run checked before: a non-resident list of $MFT
// whose run length times the cluster size wraps.
func TestReadStreamWrap(t *testing.T) {
	v := &Volume{r: bytes.NewReader(make([]byte, 4*synthCluster)), ClusterSize: 2 << 20}
	noPanic(t, func() {
		// 2^42 clusters of 2 MiB: 2^63 bytes, negative as an int64.
		if _, err := v.readStream(append(run8(1<<42, 1), 0), 4096); err == nil {
			t.Error("readStream accepted a run of 2^42 clusters")
		}
	})
}

// Runs whose clusters cannot be addressed in bytes are refused, and so
// every run walkRuns hands out multiplies by a cluster size of up to
// 2 MiB without wrapping.
func TestRunsAddressable(t *testing.T) {
	sparse := append([]byte{0x08}, le.AppendUint64(nil, 1)...)
	for _, c := range []struct {
		vcn  int64
		runs []byte
	}{
		{0, append(run8(1<<47, 1), 0)},
		{0, append(run8(maxClusters, 1), 0)},                      // ends past maxClusters
		{0, append(append(run8(1<<41, 1), run8(1<<41, 0)...), 0)}, // the stream does
		{maxClusters, append(sparse, 0)},                          // starts too far
	} {
		if runs, err := decodeRuns(c.runs, c.vcn); err == nil {
			t.Errorf("% x at %d: accepted %+v", c.runs, c.vcn, runs)
		}
	}
	if _, err := decodeRuns(append(run8(maxClusters-1, 1), 0), 0); err != nil {
		t.Errorf("a run ending at the last addressable cluster: %v", err)
	}
}

// Named stream totals add up past int64: the sum saturates.
func TestStreamsOverflow(t *testing.T) {
	rec := make([]byte, 1024)
	copy(rec, "FILE")
	le.PutUint16(rec[4:], 0x30)
	le.PutUint16(rec[6:], 3)
	le.PutUint16(rec[0x14:], 0x38)
	le.PutUint16(rec[0x16:], recInUse)
	off := 0x38
	for i := range 2 {
		a := rec[off:]
		le.PutUint32(a[0:], attrData)
		le.PutUint32(a[4:], 0x58)
		a[8] = 1
		a[9] = 1                     // name length 1
		le.PutUint16(a[0x0A:], 0x48) // name offset
		le.PutUint16(a[0x0C:], attrFlagSparse)
		le.PutUint16(a[0x20:], 0x50) // runlist offset
		le.PutUint64(a[0x28:], 1<<62)
		le.PutUint64(a[0x30:], 1<<62)
		le.PutUint64(a[0x40:], 0x6000000000000000) // total
		a[0x48] = byte('a' + i)
		off += 0x58
	}
	le.PutUint32(rec[off:], attrEnd)
	le.PutUint32(rec[0x18:], uint32(off+8))
	fixup(rec)
	var r Record
	if err := ParseRecord(rec, 20, 4096, &r); err != nil {
		t.Fatal(err)
	}
	if r.Streams < 0 {
		t.Fatalf("Streams = %d", r.Streams)
	}
	var tab Table
	tab.Files = make([]File, 32)
	for i := range tab.Files {
		tab.Files[i].first = -1
	}
	if err := tab.add(&r); err != nil {
		t.Fatal(err)
	}
	if err := tab.add(&r); err != nil {
		t.Fatal(err)
	}
	if s := tab.Files[20].Streams; s < 0 {
		t.Fatalf("File.Streams = %d", s)
	}
}

// Dirs.Lookup of a folder past the table is "not found", as Each is.
func TestLookupOutOfRange(t *testing.T) {
	var tab Table
	d := tab.Dirs()
	noPanic(t, func() {
		if _, ok := d.Lookup(RootRecord, "x"); ok {
			t.Error("found an entry in an empty table")
		}
	})
}

// A record with many names (a damaged MFT) still has its DOS names
// dropped where it has a long name, and kept where it has none.
func TestManyNames(t *testing.T) {
	const dirs, file = 40, 100
	var tab Table
	tab.Files = make([]File, file+1)
	for i := range tab.Files {
		tab.Files[i].first = -1
	}
	for _, n := range []int{8, manyNames + 8} {
		tab.names = tab.names[:0]
		tab.Files[file].first = -1
		for d := range uint32(dirs) {
			tab.Files[d].flags = fileInUse | fileDir
			add := func(name string, space uint8) {
				tab.names = append(tab.names, nameRec{name: name, parent: d, next: tab.Files[file].first, space: space})
				tab.Files[file].first = int32(len(tab.names) - 1)
			}
			if int(d) < n/2 {
				add("long name", NamespaceWin32)
			}
			if int(d) < n {
				add("LONGNA~1", NamespaceDOS)
			}
		}
		got := map[string]int{}
		tab.Names(file, func(r NameRef) { got[r.Name]++ })
		want := map[string]int{"long name": n / 2, "LONGNA~1": n - n/2}
		if got["long name"] != want["long name"] || got["LONGNA~1"] != want["LONGNA~1"] {
			t.Errorf("%d names: got %v, want %v", n, got, want)
		}
	}
}
