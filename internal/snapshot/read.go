package snapshot

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"moraina/internal/patterns"
	"moraina/internal/scan"
)

// Reader reads a snapshot's records one by one.
type Reader struct {
	Meta Meta
	// Minor is the file's minor version.
	Minor int

	src   *bufio.Reader // the file, after the header
	zr    *gzip.Reader
	br    *bufio.Reader // the decompressed records
	mtime int64
	count uint64
	// limit caps count: see recordLimit.
	limit uint64
	// in counts the compressed bytes read.
	in    *countingReader
	names nameArena
	// sealed hashes the compressed records of a sealed file.
	sealed *hashingReader
}

// Limits on what a file may expand to, so that a small crafted file cannot
// make a reader allocate gigabytes ("decompression bomb"):
//   - the records may be at most maxRatio times as large as the compressed
//     bytes read so far, plus ratioFloor;
//   - at most recordsPerByte records per compressed byte read so far, plus
//     recordsFloor: each record becomes a node of about 100 bytes, so this
//     is what bounds memory. Real snapshots take 2 to 15 compressed bytes
//     per record (a folder of 300,000 files with numbered names, equal
//     sizes and times 2.5), a crafted one can take less than 0.01;
//   - at most maxRecords records, and not many more than the metadata says
//     the scan counted (recordLimit).
const (
	maxRatio       = 200
	ratioFloor     = 1 << 20
	recordsPerByte = 4
	recordsFloor   = 1 << 16
	maxRecords     = 1 << 28
)

// recordLimit is how many records a file whose metadata counts files and
// dirs may hold: those and the root, plus links, mount points and excluded
// folders, which the totals do not count, with room to spare.
func recordLimit(m *Meta) uint64 {
	counted := uint64(max(m.Files, 0)) + uint64(max(m.Dirs, 0))
	if counted > maxRecords {
		return maxRecords
	}
	return min(2*counted+1<<16, maxRecords)
}

// countingReader counts the bytes read through it.
type countingReader struct {
	r io.Reader
	n int64
	// base is where the compressed records start: the limits below count
	// the bytes from there, so that a header padded with metadata does not
	// raise them.
	base int64
}

// body returns how many bytes of the compressed records were read (or
// buffered to be read).
func (c *countingReader) body() int64 { return max(c.n-c.base, 0) }

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// bombGuard fails once more than maxRatio times the compressed bytes read
// so far (plus ratioFloor) came out of the decompressor.
type bombGuard struct {
	r   io.Reader
	in  *countingReader
	out int64
}

func (g *bombGuard) Read(p []byte) (int, error) {
	n, err := g.r.Read(p)
	g.out += int64(n)
	if g.out > maxRatio*g.in.body()+ratioFloor {
		return n, corrupt("it expands to far more data than a snapshot of its size can hold")
	}
	return n, err
}

// readHeader reads the magic, version and metadata.
func readHeader(src *bufio.Reader) (Meta, int, error) {
	var fixed [16]byte
	if _, err := io.ReadFull(src, fixed[:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return Meta{}, 0, ErrNotSnapshot
		}
		return Meta{}, 0, err
	}
	if string(fixed[:8]) != magic {
		return Meta{}, 0, ErrNotSnapshot
	}
	if v := binary.LittleEndian.Uint16(fixed[8:]); v != major {
		return Meta{}, 0, fmt.Errorf("snapshot format %d is not supported by this version of Moraina (it reads format %d)", v, major)
	}
	size := binary.LittleEndian.Uint32(fixed[12:])
	if size > maxMeta {
		return Meta{}, 0, corrupt("metadata too large")
	}
	head := make([]byte, size)
	if _, err := io.ReadFull(src, head); err != nil {
		return Meta{}, 0, corrupt("truncated metadata")
	}
	var meta Meta
	if err := json.Unmarshal(head, &meta); err != nil {
		return Meta{}, 0, corrupt("metadata: %v", err)
	}
	if meta.RootPath == "" {
		return Meta{}, 0, corrupt("no root path")
	}
	if !IsAbsAnywhere(meta.RootPath) {
		return Meta{}, 0, corrupt("the root path %q is not absolute", meta.RootPath)
	}
	return meta, int(binary.LittleEndian.Uint16(fixed[10:])), nil
}

// NewReader reads the header of the snapshot in r.
func NewReader(r io.Reader) (*Reader, error) {
	in := &countingReader{r: r}
	src := bufio.NewReaderSize(in, 64<<10)
	meta, minorVersion, err := readHeader(src)
	if err != nil {
		return nil, err
	}
	in.base = in.n - int64(src.Buffered())
	var body flate.Reader = src
	var sealed *hashingReader
	if meta.Seal != "" {
		sealed = newHashingReader(src)
		body = sealed
	}
	zr, err := gzip.NewReader(body)
	if err != nil {
		return nil, corrupt("%v", err)
	}
	zr.Multistream(false)
	meta.Minor = minorVersion
	return &Reader{
		Meta: meta, Minor: minorVersion, src: src, zr: zr,
		br:     bufio.NewReaderSize(&bombGuard{r: zr, in: in}, 64<<10),
		limit:  recordLimit(&meta),
		in:     in,
		sealed: sealed,
	}, nil
}

// wrap turns the errors of a damaged stream into ErrCorrupt.
func wrap(err error) error {
	switch {
	case err == nil, errors.Is(err, ErrCorrupt):
		return err
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return corrupt("the file is truncated")
	case errors.Is(err, gzip.ErrChecksum), errors.Is(err, gzip.ErrHeader):
		return corrupt("%v", err)
	}
	if _, ok := errors.AsType[flate.CorruptInputError](err); ok {
		return corrupt("%v", err)
	}
	return err
}

func (r *Reader) uvarint() (uint64, error) { return binary.ReadUvarint(r.br) }
func (r *Reader) varint() (int64, error)   { return binary.ReadVarint(r.br) }

// str reads a length-prefixed string of at most limit bytes.
func (r *Reader) str(limit uint64) (string, error) {
	n, err := r.uvarint()
	switch {
	case err != nil:
		return "", err
	case n > limit:
		return "", corrupt("name too long")
	}
	return r.names.read(r.br, int(n))
}

// Next reads the next record into rec.
func (r *Reader) Next(rec *scan.Record) error {
	return wrap(r.next(rec))
}

func (r *Reader) next(rec *scan.Record) error {
	switch {
	case r.count >= r.limit:
		return corrupt("more records than the scan counted (%d files, %d folders)", r.Meta.Files, r.Meta.Dirs)
	case r.count >= recordsPerByte*uint64(r.in.body())+recordsFloor:
		return corrupt("far more records than a snapshot of its size can hold")
	}
	bits, err := r.uvarint()
	if err != nil {
		return err
	}
	*rec = scan.Record{Flags: uint32(bits & recFlagsMask)}
	if bits&bitFollowed != 0 {
		rec.Flags |= scan.RecFollowed
	}
	if bits&bitLinked != 0 {
		rec.Flags |= scan.RecLinked
	}
	if rec.Name, err = r.str(maxName); err != nil {
		return err
	}
	dt, err := r.varint()
	if err != nil {
		return err
	}
	r.mtime += dt
	rec.MTime = r.mtime
	if bits&bitTag != 0 {
		tag, err := r.uvarint()
		if err != nil {
			return err
		}
		if tag > 0xffff {
			return corrupt("bad tag")
		}
		rec.Tag = patterns.Tag(tag)
	}
	if bits&bitTarget != 0 {
		if rec.LinkTarget, err = r.str(maxTarget); err != nil {
			return err
		}
	}
	if rec.Flags&scan.RecDir != 0 {
		n, err := r.uvarint()
		if err != nil {
			return err
		}
		if n > 1<<31 {
			return corrupt("too many children")
		}
		rec.Children = int(n)
	} else {
		size, err := r.uvarint()
		if err != nil {
			return err
		}
		slack, err := r.varint()
		if err != nil {
			return err
		}
		if size > 1<<62 || slack < -(1<<62) || slack > 1<<62 {
			return corrupt("bad size")
		}
		rec.Size = int64(size)
		rec.Alloc = rec.Size + slack
	}
	r.count++
	return nil
}

// Finish reads the trailer after the last record and checks that the file
// ends there, intact. Then a sealed file's seal is checked: Meta.Sealed
// tells whether it held.
func (r *Reader) Finish() error {
	count, err := r.uvarint()
	if err != nil {
		return wrap(err)
	}
	if count != r.count {
		return corrupt("%d records, the trailer says %d", r.count, count)
	}
	var mark [len(trailerMark)]byte
	if _, err := io.ReadFull(r.br, mark[:]); err != nil {
		return wrap(err)
	}
	if string(mark[:]) != trailerMark {
		return corrupt("bad trailer")
	}
	// The end of the gzip member, which checks its CRC and length.
	if _, err := r.br.ReadByte(); !errors.Is(err, io.EOF) {
		if err == nil {
			return corrupt("data after the trailer")
		}
		return wrap(err)
	}
	if _, err := r.src.ReadByte(); !errors.Is(err, io.EOF) {
		if err == nil {
			return corrupt("data after the end")
		}
		return err
	}
	if r.sealed != nil {
		r.Meta.Sealed = checkSeal(r.Minor, &r.Meta, r.sealed.sum())
	}
	return nil
}

// Load reads a whole snapshot into a tree, as a scan would have built it.
func Load(r io.Reader) (*scan.Tree, Meta, error) {
	rd, err := NewReader(r)
	if err != nil {
		return nil, Meta{}, err
	}
	t, err := scan.BuildWith(rd.Meta.RootPath, scan.BuildOptions{WindowsNames: windowsNames(&rd.Meta)}, rd.Next)
	if err != nil {
		return nil, Meta{}, err
	}
	if err := rd.Finish(); err != nil {
		return nil, Meta{}, err
	}
	return t, rd.Meta, nil
}

// LoadFile reads the snapshot at path.
func LoadFile(path string) (*scan.Tree, Meta, error) {
	f, err := os.Open(path) //nolint:gosec // G304: opening the file the user chose is the point
	if err != nil {
		return nil, Meta{}, err
	}
	defer func() { _ = f.Close() }()
	t, meta, err := Load(f)
	if err != nil {
		return nil, Meta{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return t, meta, nil
}

// ReadMeta reads only the metadata of the snapshot at path.
func ReadMeta(path string) (Meta, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a snapshot the user saved or chose
	if err != nil {
		return Meta{}, err
	}
	defer func() { _ = f.Close() }()
	meta, _, err := readHeader(bufio.NewReaderSize(f, 4096))
	return meta, err
}

// Compare compares the tree with the snapshot in r, which must be of the
// same folder (by path; this is not checked). foldCase: see scan.NewDiff.
func Compare(t *scan.Tree, r io.Reader, foldCase bool) (*scan.Diff, Meta, error) {
	rd, err := NewReader(r)
	if err != nil {
		return nil, Meta{}, err
	}
	d, err := scan.NewDiff(t, foldCase, rd.Next)
	if err != nil {
		return nil, Meta{}, err
	}
	if err := rd.Finish(); err != nil {
		return nil, Meta{}, err
	}
	return d, rd.Meta, nil
}

// CompareFile compares the tree with the snapshot at path.
func CompareFile(t *scan.Tree, path string, foldCase bool) (*scan.Diff, Meta, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the baseline the user chose
	if err != nil {
		return nil, Meta{}, err
	}
	defer func() { _ = f.Close() }()
	d, meta, err := Compare(t, f, foldCase)
	if err != nil {
		return nil, Meta{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return d, meta, nil
}

// nameArena reads names into strings.
type nameArena struct{ buf []byte }

func (a *nameArena) read(r *bufio.Reader, n int) (string, error) {
	if n == 0 {
		return "", nil
	}
	if n > cap(a.buf) {
		a.buf = make([]byte, max(256, n))
	}
	b := a.buf[:n]
	if _, err := io.ReadFull(r, b); err != nil {
		return "", err
	}
	return string(b), nil
}
