package ntfs

import (
	"context"
	"fmt"
	"runtime"
)

// File holds what the MFT says about one file or folder, its extension
// records merged in. It is indexed by record number in Table.Files.
type File struct {
	// Size, Alloc and Total describe the unnamed data stream, see Stream.
	Size, Alloc, Total int64
	// Streams is the space taken by named streams (alternate data streams).
	Streams int64
	MTime   int64  // last write, FILETIME
	Attrs   uint32 // FILE_ATTRIBUTE_* from $STANDARD_INFORMATION
	Tag     uint32 // reparse tag, if a reparse point
	first   int32  // first name in Table.names, -1 for none
	Seq     uint16
	flags   uint16
}

const (
	fileInUse uint16 = 1 << iota
	fileDir
	fileSparse   // the unnamed data stream is sparse
	fileResident // the unnamed data stream is resident
)

// InUse reports whether the record holds a file (its base record was in use).
func (f *File) InUse() bool { return f.flags&fileInUse != 0 }

// IsDir reports whether f is a folder.
func (f *File) IsDir() bool { return f.flags&fileDir != 0 }

// Sparse reports whether the unnamed data stream is sparse.
func (f *File) Sparse() bool { return f.flags&fileSparse != 0 }

// Resident reports whether the unnamed data is stored in the record itself.
func (f *File) Resident() bool { return f.flags&fileResident != 0 }

// IsReparse reports whether f is a reparse point of any kind.
func (f *File) IsReparse() bool { return f.Attrs&AttrReparsePoint != 0 || f.Tag != 0 }

// IsLink reports whether f is a reparse point that points elsewhere
// (symlink, junction, mount point), which a scan never follows.
func (f *File) IsLink() bool { return f.IsReparse() && f.Tag&TagNameSurrogate != 0 }

// File attributes in $STANDARD_INFORMATION.
const (
	AttrReadOnly           = 0x1
	AttrHidden             = 0x2
	AttrSystem             = 0x4
	AttrSparse             = 0x200
	AttrReparsePoint       = 0x400
	AttrCompressed         = 0x800
	AttrOffline            = 0x1000
	AttrRecallOnOpen       = 0x40000
	AttrRecallOnDataAccess = 0x400000
)

// nameRec is one name, chained per record.
type nameRec struct {
	name      string
	parent    uint32
	next      int32
	parentSeq uint16
	space     uint8
}

// Table is the whole MFT, merged by base record.
type Table struct {
	Files   []File
	names   []nameRec
	targets map[uint32]string // link targets by record
	wof     map[uint32]int64  // WofCompressedData stream sizes by record
	// Skipped counts records that could not be parsed (damaged).
	Skipped int
	// Records is the number of MFT records read.
	Records uint64

	// The runlists of the data streams, kept only by ReadTableRuns (see
	// extents.go): segHead[r] is 1 + the offset in runs of record r's
	// last segment added, 0 for none.
	runs    []byte
	segHead []uint32

	// early holds extension records read before their base record (the
	// MFT is read in parallel): whether they belong to it is known once
	// the base is read (see add).
	early []Record
}

// RootRecord is the record number of the root folder.
const RootRecord = 5

// FirstUserRecord is the first record that is not a metafile ($MFT,
// $LogFile, …).
const FirstUserRecord = 16

// Target returns where the link in record rec points, or "".
func (t *Table) Target(rec uint32) string { return t.targets[rec] }

// Wof returns the space taken by the WofCompressedData stream of record rec,
// where the Windows Overlay Filter keeps a compressed file's data; 0 if none.
func (t *Table) Wof(rec uint32) int64 { return t.wof[rec] }

// NameRef is one name of a file as a link in its parent folder.
type NameRef struct {
	Name   string
	Parent uint32
}

// Names calls fn for each name of record rec as it appears in folders: a
// DOS short name is left out when the file has a long name in the same
// folder, and names whose parent is not a live folder (stale entries)
// are dropped.
func (t *Table) Names(rec uint32, fn func(NameRef)) {
	t.eachName(rec, func(i int32) {
		n := &t.names[i]
		fn(NameRef{n.name, n.parent})
	})
}

// eachName calls fn with the index in t.names of each name Names reports.
func (t *Table) eachName(rec uint32, fn func(i int32)) {
	if int(rec) >= len(t.Files) {
		return
	}
	var long map[uint32]bool // parents with a long name, for records with many names
	checked := false
	for i := t.Files[rec].first; i >= 0; i = t.names[i].next {
		n := &t.names[i]
		if !t.liveParent(n) {
			continue
		}
		if n.space == NamespaceDOS {
			if !checked {
				long, checked = t.longParents(rec), true
			}
			if long == nil && t.hasLongName(rec, n.parent) || long[n.parent] {
				continue
			}
		}
		fn(i)
	}
}

// manyNames is how many names a record may have before eachName looks
// its DOS names up in a map rather than going through its names for
// each: only a damaged MFT feeds one record so many names that this
// would take quadratic time.
const manyNames = 32

// longParents returns the folders where record rec has a long name, or
// nil if it has no more than manyNames names.
func (t *Table) longParents(rec uint32) map[uint32]bool {
	n := 0
	for i := t.Files[rec].first; i >= 0 && n <= manyNames; i = t.names[i].next {
		n++
	}
	if n <= manyNames {
		return nil
	}
	long := map[uint32]bool{}
	for i := t.Files[rec].first; i >= 0; i = t.names[i].next {
		if n := &t.names[i]; n.space != NamespaceDOS {
			long[n.parent] = true
		}
	}
	return long
}

func (t *Table) liveParent(n *nameRec) bool {
	if int(n.parent) >= len(t.Files) {
		return false
	}
	p := &t.Files[n.parent]
	return p.InUse() && p.IsDir() && (n.parentSeq == 0 || p.Seq == n.parentSeq)
}

func (t *Table) hasLongName(rec, parent uint32) bool {
	for i := t.Files[rec].first; i >= 0; i = t.names[i].next {
		if n := &t.names[i]; n.parent == parent && n.space != NamespaceDOS {
			return true
		}
	}
	return false
}

// Progress is called while ReadTable runs with the records read so far.
type Progress func(done, total uint64)

// ReadTable reads every record of the MFT into a Table. progress, if not
// nil, is called after each chunk from the calling goroutine.
func (v *Volume) ReadTable(ctx context.Context, progress Progress) (*Table, error) {
	return v.readTable(ctx, progress, false)
}

// ReadTableRuns reads the table like ReadTable and also keeps the
// runlists of every file's data streams, for Extents: where the data is
// on the volume. That costs about 4 bytes per record plus 12 per file
// with data outside its record (see extents.go).
func (v *Volume) ReadTableRuns(ctx context.Context, progress Progress) (*Table, error) {
	return v.readTable(ctx, progress, true)
}

func (v *Volume) readTable(ctx context.Context, progress Progress, keepRuns bool) (*Table, error) {
	total := v.Records()
	t := &Table{Files: make([]File, total)}
	for i := range t.Files {
		t.Files[i].first = -1
	}
	if keepRuns {
		t.segHead = make([]uint32, total)
	}
	workers := min(max(runtime.NumCPU()/2, 1), 4)
	err := v.readRecords(ctx, workers, keepRuns, func(b *Batch) error {
		t.Skipped += b.Skipped
		t.Records += b.Count
		for i := range b.Records {
			if err := t.add(&b.Records[i]); err != nil {
				return err
			}
		}
		if progress != nil {
			progress(t.Records, total)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := t.addEarly(); err != nil {
		return nil, err
	}
	return t, nil
}

// addEarly adds the extension records read before their base records,
// now that all are read; those of a base not in use are dropped.
func (t *Table) addEarly() error {
	early := t.early
	t.early = nil
	for i := range early {
		if !t.Files[early[i].Base].InUse() {
			continue
		}
		if err := t.add(&early[i]); err != nil {
			return err
		}
	}
	return nil
}

// belongs reports whether the extension record r is to be merged into
// its base record f now. It belongs to it only while that is the same
// file: a stale one left from a deleted file whose record was reused
// names an older sequence number. One read before its base is held for
// addEarly.
func (t *Table) belongs(r *Record, f *File) bool {
	if !f.InUse() {
		t.early = append(t.early, *r)
		return false
	}
	return r.BaseSeq == 0 || r.BaseSeq == f.Seq
}

// add merges a record into the table: a base record's own fields, and the
// names, data and reparse point of base and extension records alike.
func (t *Table) add(r *Record) error {
	target := r.Num
	if r.Extension {
		target = r.Base
	}
	if target >= uint64(len(t.Files)) {
		t.Skipped++
		return nil
	}
	f := &t.Files[target]
	if r.Extension && !t.belongs(r, f) {
		return nil
	}
	if !r.Extension {
		f.flags |= fileInUse
		f.Seq = r.Seq
		if r.Dir {
			f.flags |= fileDir
		}
		if r.HasInfo {
			f.MTime, f.Attrs = r.MTime, r.Attrs
		}
	}
	for _, n := range r.Names {
		if n.Parent >= uint64(len(t.Files)) {
			continue
		}
		if len(t.names) >= maxRecords {
			return fmt.Errorf("ntfs: too many names: %w", ErrCorrupt)
		}
		t.names = append(t.names, nameRec{name: n.Name, parent: uint32(n.Parent), parentSeq: n.ParentSeq, space: n.Namespace, next: f.first})
		f.first = int32(len(t.names) - 1)
	}
	if r.HasData {
		f.Size, f.Alloc, f.Total = r.Data.Size, r.Data.Alloc, r.Data.Total
		f.flags &^= fileSparse | fileResident
		if r.Data.Sparse {
			f.flags |= fileSparse
		}
		if r.Data.Resident {
			f.flags |= fileResident
		}
	}
	if err := t.addSegments(uint32(target), r.Segments); err != nil {
		return err
	}
	f.Streams = addSat(f.Streams, r.Streams)
	if r.Wof > 0 {
		if t.wof == nil {
			t.wof = map[uint32]int64{}
		}
		t.wof[uint32(target)] = addSat(t.wof[uint32(target)], r.Wof)
	}
	if r.HasReparse {
		f.Tag = r.Tag
		if r.Target != "" {
			if t.targets == nil {
				t.targets = map[uint32]string{}
			}
			t.targets[uint32(target)] = r.Target
		}
	}
	return nil
}

// Filetime is the number of 100 ns intervals in a second and the
// FILETIME of the unix epoch.
const (
	filetimePerSecond = 10_000_000
	filetimeUnixEpoch = 116444736000000000
)

// UnixSeconds converts a FILETIME to unix seconds, rounding down; 0 stays 0.
func UnixSeconds(ft int64) int64 {
	if ft == 0 {
		return 0
	}
	d := ft - filetimeUnixEpoch
	s := d / filetimePerSecond
	if d%filetimePerSecond < 0 {
		s--
	}
	return s
}
