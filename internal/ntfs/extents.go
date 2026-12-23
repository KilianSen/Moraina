package ntfs

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

// Where files are on the volume: the runlists of their data streams.
//
// A disk map needs, for every file, the clusters its data takes. Windows
// answers that one file at a time (FSCTL_GET_RETRIEVAL_POINTERS, some ten
// thousand files a second), while the MFT holds it for all of them, read
// in seconds. ReadTableRuns keeps the runlists as the records store them,
// encoded (a few bytes per run), and Extents decodes those of one record
// when asked: decoded up front, the runs of millions of files would take
// ten times the memory.
//
// The segments are kept in one buffer, chained per record like the names,
// as the batches of records arrive in no particular order (an extension
// record may come before its base record). Each entry is
//
//	next   uint32  1 + offset of the record's previous entry, 0 for none
//	flags  byte    entryNamed: a named stream, its hash follows
//	stream uint32  only for a named stream
//	vcn    uvarint first cluster of the stream the segment maps
//	n      uvarint length of the runlist
//	runs   [n]byte the runlist, up to and including its terminating zero
//
// A file in one piece takes 4 + 1 + 1 + 1 + about 6 bytes of runlist, 13
// in all, plus 4 per record for the head of its chain.

const entryNamed = 1

// Run is a range of a stream's clusters on the volume.
type Run struct {
	LCN    int64 // first cluster on the volume
	Length int64 // in clusters
}

// HasRuns reports whether the table kept the runlists (ReadTableRuns).
func (t *Table) HasRuns() bool { return t.segHead != nil }

// addSegments adds the segments of a record whose base record is rec, if
// the table keeps runlists.
func (t *Table) addSegments(rec uint32, segs []Segment) error {
	if t.segHead == nil {
		return nil
	}
	for _, sg := range segs {
		if err := t.addSegment(rec, sg); err != nil {
			return err
		}
	}
	return nil
}

// addSegment adds a segment of record rec to the runlist buffer.
func (t *Table) addSegment(rec uint32, sg Segment) error {
	if sg.VCN < 0 {
		return nil
	}
	start := len(t.runs)
	if start+len(sg.Runs)+32 > math.MaxUint32 {
		return fmt.Errorf("ntfs: runlists over 4 GiB: %w", ErrCorrupt)
	}
	t.runs = binary.LittleEndian.AppendUint32(t.runs, t.segHead[rec])
	if sg.Stream != 0 {
		t.runs = append(t.runs, entryNamed)
		t.runs = binary.LittleEndian.AppendUint32(t.runs, sg.Stream)
	} else {
		t.runs = append(t.runs, 0)
	}
	t.runs = binary.AppendUvarint(t.runs, uint64(sg.VCN))
	t.runs = binary.AppendUvarint(t.runs, uint64(len(sg.Runs)))
	t.runs = append(t.runs, sg.Runs...)
	t.segHead[rec] = uint32(start) + 1
	return nil
}

// segRef is a decoded entry of the runlist buffer.
type segRef struct {
	stream uint32
	vcn    int64
	runs   []byte
}

// segments appends the segments of record rec to dst.
func (t *Table) segments(rec uint32, dst []segRef) ([]segRef, error) {
	for at := t.segHead[rec]; at != 0; {
		b := t.runs[at-1:]
		if len(b) < 5 {
			return dst, ErrCorrupt
		}
		next := binary.LittleEndian.Uint32(b)
		s := segRef{}
		b = b[5:]
		if t.runs[at-1+4]&entryNamed != 0 {
			s.stream = binary.LittleEndian.Uint32(b)
			b = b[4:]
		}
		vcn, k := binary.Uvarint(b)
		b = b[k:]
		n, k2 := binary.Uvarint(b)
		b = b[k2:]
		if k <= 0 || k2 <= 0 || n > uint64(len(b)) {
			return dst, ErrCorrupt
		}
		s.vcn, s.runs = int64(vcn), b[:n]
		dst = append(dst, s)
		at = next
	}
	return dst, nil
}

// Extents appends to dst where the data of record rec is on the volume:
// the runs of its unnamed data stream, in the order of the stream, as
// FSCTL_GET_RETRIEVAL_POINTERS reports them, or with named the runs of
// all its data streams (for metafiles, whose space is in named streams
// such as $UsnJrnl:$J), the unnamed one first. Sparse runs (holes, and
// the unused part of compression units) take no clusters and are left
// out. Adjacent runs are not joined. A file whose data is in its record,
// or that has none, has no runs.
//
// It fails with ErrCorrupt when a stream's segments do not follow each
// other (an extension record missing or damaged): its runs would be
// incomplete; dst is then returned as it was. Without ReadTableRuns it
// returns dst unchanged.
func (t *Table) Extents(rec uint32, named bool, dst []Run) ([]Run, error) {
	if t.segHead == nil || int(rec) >= len(t.segHead) {
		return dst, nil
	}
	orig := len(dst)
	var buf [4]segRef
	segs, err := t.segments(rec, buf[:0])
	if err != nil {
		return dst, err
	}
	if !named {
		segs = slices.DeleteFunc(segs, func(s segRef) bool { return s.stream != 0 })
	}
	// Entries are chained newest first; the stream and then its VCN give
	// the order. The unnamed stream (0) comes first.
	slices.SortFunc(segs, func(a, b segRef) int {
		if a.stream != b.stream {
			return cmpU64(uint64(a.stream), uint64(b.stream))
		}
		return cmpI64(a.vcn, b.vcn)
	})
	var next int64
	for i, s := range segs {
		if i == 0 || s.stream != segs[i-1].stream {
			next = 0
		}
		if s.vcn != next {
			return dst[:orig], fmt.Errorf("ntfs: record %d: stream segment at cluster %d, want %d: %w", rec, s.vcn, next, ErrCorrupt)
		}
		err := walkRuns(s.runs, s.vcn, func(r run) {
			if r.lcn >= 0 {
				dst = append(dst, Run{LCN: r.lcn, Length: r.length})
			}
			next = r.vcn + r.length
		})
		if err != nil {
			return dst[:orig], fmt.Errorf("ntfs: record %d: %w", rec, err)
		}
	}
	return dst, nil
}
