// Package ntfs reads the Master File Table of an NTFS volume directly, read
// only, from an io.ReaderAt (a volume device such as \\.\C: or an image
// file). It knows just enough of the format to list every file with its
// names, parent folders, sizes, times and attributes: a disk analyzer's
// view, far faster than listing the folders one by one.
//
// Everything read from the disk is bounds-checked: a damaged record is
// skipped with an error, never a panic or an endless loop.
package ntfs

import (
	"encoding/binary"
	"errors"
	"math"
	"unicode/utf16"
)

var le = binary.LittleEndian

// Errors for records that cannot be used.
var (
	ErrNotInUse  = errors.New("ntfs: record not in use")
	ErrSignature = errors.New("ntfs: bad record signature")
	ErrFixup     = errors.New("ntfs: update sequence mismatch")
	ErrCorrupt   = errors.New("ntfs: corrupt record")
)

// Attribute types.
const (
	attrStandardInfo  = 0x10
	attrAttributeList = 0x20
	attrFileName      = 0x30
	attrData          = 0x80
	attrReparsePoint  = 0xC0
	attrEnd           = 0xFFFFFFFF
)

// Attribute header flags.
const (
	attrFlagCompressed = 0x0001
	attrFlagSparse     = 0x8000
)

// Record header flags.
const (
	recInUse = 0x0001
	recDir   = 0x0002 // has a file name index: a directory
)

// Name namespaces of $FILE_NAME.
const (
	NamespacePOSIX    = 0
	NamespaceWin32    = 1
	NamespaceDOS      = 2 // an 8.3 short name next to a long Win32 name
	NamespaceWin32DOS = 3 // a name that is valid as both
)

// Reparse tags with a meaning here.
const (
	TagMountPoint    = 0xA0000003 // junctions and folder mount points
	TagSymlink       = 0xA000000C
	TagNameSurrogate = 0x20000000 // the tag points somewhere else
)

// fixupStride is the block size the update sequence protects, whatever
// the sector size.
const fixupStride = 512

// Name is one $FILE_NAME of a record: a file has one per hard link, plus
// a DOS short name for long names.
type Name struct {
	Name      string
	Parent    uint64 // record number of the folder
	ParentSeq uint16
	Namespace uint8
}

// Stream is the size of a $DATA attribute.
type Stream struct {
	Size  int64 // logical size (end of file)
	Alloc int64 // allocated size as the attribute header states it
	// Total is the space really taken: for compressed and sparse
	// streams the clusters actually allocated, else Alloc.
	Total    int64
	Resident bool
	Sparse   bool
}

// Record is what ParseRecord found in one MFT record. Extension records
// (Extension set) hold attributes of their base record that did not fit.
type Record struct {
	Num       uint64
	Seq       uint16
	Base      uint64 // base record number of an extension record
	Extension bool   // an extension record ($MFT's have Base 0)
	BaseSeq   uint16
	Dir       bool

	HasInfo bool   // $STANDARD_INFORMATION was present (base records)
	Attrs   uint32 // FILE_ATTRIBUTE_* from $STANDARD_INFORMATION
	MTime   int64  // last write, FILETIME

	Names []Name

	// HasData is set when the first segment (VCN 0) of the unnamed $DATA
	// is in this record, Data then holds its sizes.
	HasData bool
	Data    Stream
	// Streams is the space taken by named data streams (alternate data
	// streams) whose first segment is in this record.
	Streams int64
	// Wof is the space taken by the WofCompressedData stream, where the
	// Windows Overlay Filter keeps the data of a file it compressed.
	Wof int64

	HasReparse bool
	Tag        uint32
	Target     string // where a symlink or junction points, if known

	HasList bool // has an $ATTRIBUTE_LIST: more attributes live elsewhere

	// Segments are the runlists of the non-resident $DATA attributes in
	// this record, pointing into the record's bytes: where the data is on
	// the volume. A stream too fragmented for one record continues in
	// segments of extension records, each starting at its own VCN.
	Segments []Segment

	cluster int64 // cluster size, for sparse streams without a stated allocation
}

// Segment is one non-resident $DATA attribute: a piece of a stream's
// runlist, as stored, covering the stream from cluster VCN on.
type Segment struct {
	VCN int64
	// Runs is the encoded runlist. Its cluster offsets start from 0 in
	// every segment, so a segment decodes on its own.
	Runs []byte
	// Stream is 0 for the unnamed stream, else a hash of the stream's
	// name (never 0), telling the segments of different named streams
	// apart without keeping the names.
	Stream uint32
}

func (r *Record) reset(num uint64) {
	names, segs := r.Names[:0], r.Segments[:0]
	*r = Record{Num: num, Names: names, Segments: segs}
}

// attr is one attribute of a record, its slices pointing into the record.
type attr struct {
	typ      uint32
	nonRes   bool
	flags    uint16
	name     []byte // UTF-16LE
	value    []byte // resident value
	startVCN uint64
	lastVCN  int64
	runs     []byte // non-resident runlist
	alloc    int64
	size     int64
	total    int64
	hasTotal bool
}

// applyFixups checks and undoes the update sequence of a record or index
// block in place.
func applyFixups(b []byte) error {
	if len(b) < 8 || len(b)%fixupStride != 0 {
		return ErrCorrupt
	}
	off, count := int(le.Uint16(b[4:])), int(le.Uint16(b[6:]))
	if count < 2 || (count-1)*fixupStride != len(b) || off < 8 || off+2*count > len(b) {
		return ErrFixup
	}
	usn := b[off : off+2]
	for i := 1; i < count; i++ {
		end := i * fixupStride
		if b[end-2] != usn[0] || b[end-1] != usn[1] {
			return ErrFixup
		}
		b[end-2], b[end-1] = b[off+2*i], b[off+2*i+1]
	}
	return nil
}

// header checks a record's header and fixups and returns its attribute
// area.
func header(b []byte) (flags uint16, attrs []byte, err error) {
	if len(b) < 0x30 {
		return 0, nil, ErrCorrupt
	}
	if string(b[0:4]) != "FILE" {
		return 0, nil, ErrSignature
	}
	if err := applyFixups(b); err != nil {
		return 0, nil, err
	}
	flags = le.Uint16(b[0x16:])
	first, used := int(le.Uint16(b[0x14:])), int(le.Uint32(b[0x18:]))
	if used > len(b) || first < 0x18 || first+8 > used {
		return flags, nil, ErrCorrupt
	}
	return flags, b[first:used], nil
}

// walkAttrs calls fn for each attribute in area until fn returns false.
func walkAttrs(area []byte, fn func(a *attr) bool) error {
	var a attr
	for off := 0; ; {
		if off+8 > len(area) {
			return ErrCorrupt // no end marker
		}
		typ := le.Uint32(area[off:])
		if typ == attrEnd {
			return nil
		}
		length := int(le.Uint32(area[off+4:]))
		if length < 0x18 || length > len(area)-off {
			return ErrCorrupt
		}
		h := area[off : off+length]
		if err := parseAttr(h, &a); err != nil {
			return err
		}
		a.typ = typ
		if !fn(&a) {
			return nil
		}
		off += length
	}
}

func parseAttr(h []byte, a *attr) error {
	*a = attr{nonRes: h[8] != 0, flags: le.Uint16(h[0x0C:])}
	nameLen, nameOff := int(h[9])*2, int(le.Uint16(h[0x0A:]))
	if nameLen > 0 {
		if nameOff+nameLen > len(h) {
			return ErrCorrupt
		}
		a.name = h[nameOff : nameOff+nameLen]
	}
	if !a.nonRes {
		vlen, voff := int(le.Uint32(h[0x10:])), int(le.Uint16(h[0x14:]))
		if voff > len(h) || vlen > len(h)-voff {
			return ErrCorrupt
		}
		a.value = h[voff : voff+vlen]
		a.size = int64(vlen)
		a.alloc = (a.size + 7) &^ 7 // what Windows reports for resident data
		a.total = a.alloc
		return nil
	}
	if len(h) < 0x40 {
		return ErrCorrupt
	}
	a.startVCN = le.Uint64(h[0x10:])
	a.lastVCN = int64(le.Uint64(h[0x18:]) & (1<<48 - 1))
	runOff := int(le.Uint16(h[0x20:]))
	if runOff < 0x40 || runOff > len(h) {
		return ErrCorrupt
	}
	a.runs = h[runOff:]
	a.alloc = int64(le.Uint64(h[0x28:]))
	a.size = int64(le.Uint64(h[0x30:]))
	a.total = a.alloc
	if a.flags&(attrFlagCompressed|attrFlagSparse) != 0 && runOff >= 0x48 {
		a.total = int64(le.Uint64(h[0x40:]))
		a.hasTotal = true
	}
	if a.alloc < 0 || a.size < 0 || a.total < 0 {
		return ErrCorrupt
	}
	return nil
}

// wofName is the name of the stream holding WOF-compressed data.
const wofName = "WofCompressedData"

// isWofName reports whether the UTF-16LE stream name b is wofName.
func isWofName(b []byte) bool {
	if len(b) != 2*len(wofName) {
		return false
	}
	for i := range len(wofName) {
		if b[2*i] != wofName[i] || b[2*i+1] != 0 {
			return false
		}
	}
	return true
}

// ParseRecord parses the MFT record num in b, which must be exactly one
// record long and is modified (the fixups are undone). It returns
// ErrNotInUse for free records. r is reset and reused, including its
// Names slice. clusterSize is used for sparse streams that do not state
// how much they allocate.
func ParseRecord(b []byte, num uint64, clusterSize int, r *Record) error {
	r.reset(num)
	r.cluster = int64(clusterSize)
	flags, area, err := header(b)
	if err != nil {
		return err
	}
	if flags&recInUse == 0 {
		return ErrNotInUse
	}
	r.Seq = le.Uint16(b[0x10:])
	base := le.Uint64(b[0x20:])
	r.Base, r.BaseSeq = base&(1<<48-1), uint16(base>>48)
	r.Extension = base != 0
	r.Dir = flags&recDir != 0
	var perr error
	err = walkAttrs(area, func(a *attr) bool {
		perr = r.add(a)
		return perr == nil
	})
	if err != nil {
		return err
	}
	return perr
}

func (r *Record) add(a *attr) error {
	switch a.typ {
	case attrStandardInfo:
		if a.nonRes || len(a.value) < 0x24 {
			return ErrCorrupt
		}
		r.HasInfo = true
		r.MTime = int64(le.Uint64(a.value[0x08:]))
		r.Attrs = le.Uint32(a.value[0x20:])
	case attrAttributeList:
		r.HasList = true
	case attrFileName:
		v := a.value
		if a.nonRes || len(v) < 0x42 {
			return ErrCorrupt
		}
		n := int(v[0x40]) * 2
		if 0x42+n > len(v) {
			return ErrCorrupt
		}
		parent := le.Uint64(v)
		r.Names = append(r.Names, Name{
			Name:      decodeName(v[0x42 : 0x42+n]),
			Parent:    parent & (1<<48 - 1),
			ParentSeq: uint16(parent >> 48),
			Namespace: v[0x41],
		})
	case attrData:
		if a.nonRes && a.startVCN <= 1<<48 {
			r.Segments = append(r.Segments, Segment{VCN: int64(a.startVCN), Runs: a.runs, Stream: streamHash(a.name)})
		}
		if a.nonRes && a.startVCN != 0 {
			return nil // a later segment: the sizes are in the first one
		}
		if a.nonRes && !a.hasTotal && r.cluster > 0 && mulSat(a.lastVCN+1, r.cluster) >= a.alloc {
			// No stated allocation, but the whole stream in this segment
			// ($BadClus:$Bad: one sparse run as large as the volume): count
			// the runs that are allocated. Saturating: the runs of a
			// damaged record can add up to more than an int64 holds.
			a.total = min(a.total, mulSat(allocatedClusters(a.runs), r.cluster))
		}
		if len(a.name) > 0 {
			r.Streams = addSat(r.Streams, a.total)
			if isWofName(a.name) {
				r.Wof = addSat(r.Wof, a.total)
			}
			return nil
		}
		r.HasData = true
		r.Data = Stream{Size: a.size, Alloc: a.alloc, Total: a.total, Resident: !a.nonRes, Sparse: a.flags&attrFlagSparse != 0}
	case attrReparsePoint:
		if a.nonRes {
			// Rare (large reparse data); the tag is then unknown here, but
			// $STANDARD_INFORMATION still marks it a reparse point.
			r.HasReparse = true
			return nil
		}
		if len(a.value) < 8 {
			return ErrCorrupt
		}
		r.HasReparse = true
		r.Tag = le.Uint32(a.value)
		r.Target = reparseTarget(r.Tag, a.value[8:])
	}
	return nil
}

// streamHash returns 0 for the unnamed stream and an FNV-1a hash of the
// UTF-16LE name b, never 0, for a named one.
func streamHash(b []byte) uint32 {
	if len(b) == 0 {
		return 0
	}
	h := uint32(2166136261)
	for _, c := range b {
		h = (h ^ uint32(c)) * 16777619
	}
	return max(h, 1)
}

// decodeName decodes a UTF-16LE name. Unpaired surrogates become U+FFFD,
// as in golang.org/x/sys/windows.UTF16ToString, which the folder lister
// uses.
func decodeName(b []byte) string {
	ascii := true
	for i := 0; i+1 < len(b); i += 2 {
		if b[i] >= 0x80 || b[i+1] != 0 {
			ascii = false
			break
		}
	}
	if ascii {
		s := make([]byte, len(b)/2)
		for i := range s {
			s[i] = b[2*i]
		}
		return string(s)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = le.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// reparseTarget returns where a symlink or mount point points, like
// os.Readlink on Windows: a relative symlink as stored, \??\C:\x as C:\x,
// \??\UNC\s\x as \\s\x, and other NT paths (\??\Volume{…}\) with the
// \\?\ prefix (os.Readlink resolves those through the object manager,
// which an image cannot).
func reparseTarget(tag uint32, d []byte) string {
	var buf []byte
	relative := false
	switch tag {
	case TagMountPoint:
		if len(d) < 8 {
			return ""
		}
		buf = d[8:]
	case TagSymlink:
		if len(d) < 12 {
			return ""
		}
		relative = le.Uint32(d[8:])&1 != 0
		buf = d[12:]
	default:
		return ""
	}
	off, n := int(le.Uint16(d[0:])), int(le.Uint16(d[2:]))
	if n%2 != 0 || off > len(buf) || n > len(buf)-off {
		return ""
	}
	s := decodeName(buf[off : off+n])
	if relative {
		return s
	}
	rest, ok := cutPrefix(s, `\??\`)
	switch {
	case !ok:
		return s
	case len(rest) >= 2 && rest[1] == ':':
		return rest
	case len(rest) >= 4 && rest[:4] == `UNC\`:
		return `\\` + rest[4:]
	}
	return `\\?\` + rest
}

func cutPrefix(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):], true
	}
	return s, false
}

// mulSat returns a*b for a, b >= 0, or math.MaxInt64 if that overflows.
func mulSat(a, b int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	if a > math.MaxInt64/b {
		return math.MaxInt64
	}
	return a * b
}

// addSat returns a+b for a, b >= 0, or math.MaxInt64 if that overflows.
func addSat(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// allocatedClusters counts the clusters a runlist allocates (its runs that
// are not sparse), stopping at the first malformed run.

func allocatedClusters(b []byte) int64 {
	var n int64
	for off := 0; off < len(b) && b[off] != 0; {
		ln, lo := int(b[off]&0x0F), int(b[off]>>4)
		if ln == 0 || ln > 8 || lo > 8 || off+1+ln+lo > len(b) {
			break
		}
		length := int64(readUint(b[off+1 : off+1+ln]))
		if length <= 0 || length > 1<<48 {
			break
		}
		if lo > 0 {
			n += length
		}
		off += 1 + ln + lo
	}
	return n
}
