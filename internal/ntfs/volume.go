package ntfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
)

// ErrNotNTFS is returned by Open for a volume without an NTFS boot sector.
var ErrNotNTFS = errors.New("ntfs: not an NTFS volume")

// Limits that keep a damaged boot sector or $MFT from making the reader
// allocate or loop without end.
const (
	maxRecordSize = 64 << 10
	maxRecords    = 1<<31 - 1 // record numbers are kept in int32 indexes
	maxMFTRuns    = 1 << 20
	// maxClusters bounds cluster numbers and counts: times the largest
	// cluster size (2 MiB) it still fits an int64, so that no byte offset
	// or length computed from a run wraps. 2^42 clusters is 16 PiB even
	// at 4 KiB, far past what NTFS addresses (2^32 clusters).
	maxClusters = 1<<42 - 1
	// chunkSize is how much of the MFT one read fetches.
	chunkSize = 4 << 20
)

// Volume is an NTFS volume opened for reading its MFT.
type Volume struct {
	r           io.ReaderAt
	SectorSize  int
	ClusterSize int
	RecordSize  int
	// MFTSize is the size of the MFT in bytes; Records() = MFTSize/RecordSize.
	MFTSize int64
	// Size is the size of the filesystem in bytes, as its boot sector
	// gives it (the backup boot sector lies just after); 0 if it gives
	// none.
	Size int64
	runs []run
}

// run is a contiguous extent of the MFT on disk.
type run struct {
	vcn, lcn, length int64 // in clusters; lcn < 0 for a sparse run
}

// Open reads the boot sector and the location of the MFT.
func Open(r io.ReaderAt) (*Volume, error) {
	// 4096 bytes: on a disk with 4 KiB sectors a raw volume can only be
	// read in whole sectors.
	boot := make([]byte, 4096)
	n, err := r.ReadAt(boot, 0)
	if n < 512 {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, fmt.Errorf("ntfs: reading the boot sector: %w", err)
	}
	v, mftLCN, err := parseBoot(boot[:n])
	if err != nil {
		return nil, err
	}
	v.r = r
	if err := v.readMFTRuns(mftLCN); err != nil {
		return nil, err
	}
	return v, nil
}

func parseBoot(b []byte) (*Volume, int64, error) {
	if string(b[3:11]) != "NTFS    " || b[510] != 0x55 || b[511] != 0xAA {
		return nil, 0, ErrNotNTFS
	}
	sector := int(le.Uint16(b[0x0B:]))
	if sector < 256 || sector > 4096 || sector&(sector-1) != 0 {
		return nil, 0, fmt.Errorf("%w: sector size %d", ErrNotNTFS, sector)
	}
	spc := int(b[0x0D])
	if spc > 0x80 {
		// Clusters over 64 KiB (Windows 10 1709+): the size is 2^(256-n) sectors.
		shift := 256 - spc
		if shift > 12 {
			return nil, 0, fmt.Errorf("%w: sectors per cluster %#x", ErrNotNTFS, spc)
		}
		spc = 1 << shift
	}
	if spc == 0 || spc&(spc-1) != 0 {
		return nil, 0, fmt.Errorf("%w: sectors per cluster %d", ErrNotNTFS, spc)
	}
	cluster := sector * spc
	if cluster > 2<<20 {
		return nil, 0, fmt.Errorf("%w: cluster size %d", ErrNotNTFS, cluster)
	}
	var record int
	switch c := int8(b[0x40]); {
	case c < 0 && c >= -20:
		record = 1 << -c
	case c > 0:
		record = int(c) * cluster
	default:
		return nil, 0, fmt.Errorf("%w: record size code %d", ErrNotNTFS, c)
	}
	if record < fixupStride || record > maxRecordSize || record&(record-1) != 0 {
		return nil, 0, fmt.Errorf("%w: record size %d", ErrNotNTFS, record)
	}
	lcn := int64(le.Uint64(b[0x30:]))
	if lcn <= 0 || lcn > maxClusters {
		return nil, 0, fmt.Errorf("%w: MFT cluster %d", ErrNotNTFS, lcn)
	}
	var size int64
	if n := le.Uint64(b[0x28:]); n > 0 && n < 1<<48 {
		size = int64(n) * int64(sector)
	}
	return &Volume{SectorSize: sector, ClusterSize: cluster, RecordSize: record, Size: size}, lcn, nil
}

// Records returns the number of records in the MFT.
func (v *Volume) Records() uint64 { return uint64(v.MFTSize / int64(v.RecordSize)) }

// readMFTRuns reads record 0, $MFT itself, for where the MFT is. If the MFT
// is so fragmented that its runlist continues in extension records (it has
// an $ATTRIBUTE_LIST), those are read too.
func (v *Volume) readMFTRuns(lcn int64) error {
	// Record 0 is at the start of the MFT; read whole clusters (and so
	// whole sectors) covering it.
	n := roundUp(v.RecordSize, v.ClusterSize)
	buf := make([]byte, n)
	if _, err := v.r.ReadAt(buf, lcn*int64(v.ClusterSize)); err != nil {
		return fmt.Errorf("ntfs: reading $MFT: %w", err)
	}
	segs, list, err := mftSegments(buf[:v.RecordSize])
	if err != nil {
		return fmt.Errorf("ntfs: $MFT record: %w", err)
	}
	if list.nonRes {
		// An MFT in thousands of pieces: the list itself is out in clusters.
		if list.value, err = v.readStream(list.runs, list.size); err != nil {
			return fmt.Errorf("ntfs: $MFT attribute list: %w", err)
		}
	}
	if len(segs) == 0 || segs[0].vcn != 0 {
		return fmt.Errorf("ntfs: $MFT has no data: %w", ErrCorrupt)
	}
	v.MFTSize = segs[0].size
	if v.runs, err = decodeRuns(segs[0].runs, 0); err != nil {
		return err
	}
	if list.value != nil {
		if err := v.readListedSegments(list.value); err != nil {
			return err
		}
	}
	// At least the reserved metafile records, the root among them, and
	// no more than the volume holds.
	if v.MFTSize < int64(v.RecordSize)*FirstUserRecord || v.MFTSize/int64(v.RecordSize) > maxRecords ||
		v.Size > 0 && v.MFTSize > v.Size {
		return fmt.Errorf("ntfs: $MFT size %d: %w", v.MFTSize, ErrCorrupt)
	}
	cs := int64(v.ClusterSize)
	have := int64(0)
	for _, r := range v.runs {
		// $MFT is never sparse: a sparse run would let a damaged record
		// claim a table of any size without a cluster behind it.
		if r.lcn < 0 || v.Size > 0 && mulSat(r.lcn+r.length, cs) > v.Size+cs {
			return fmt.Errorf("ntfs: $MFT run at cluster %d: %w", r.lcn, ErrCorrupt)
		}
		have += r.length
	}
	if mulSat(have, cs) < v.MFTSize {
		return fmt.Errorf("ntfs: $MFT runs cover %d of %d bytes: %w", mulSat(have, cs), v.MFTSize, ErrCorrupt)
	}
	if v.Size == 0 {
		// No volume size to check against: the end of the MFT must at
		// least be there to read.
		if err := v.readVirtual(make([]byte, cs), (v.MFTSize-1)/cs*cs); err != nil {
			return fmt.Errorf("ntfs: reading the end of $MFT: %w", err)
		}
	}
	return nil
}

// segment is one $DATA attribute of $MFT.
type segment struct {
	vcn  uint64
	size int64 // real size, valid in the first segment
	runs []byte
}

// mftSegments returns the unnamed $DATA segments of a record and, if it
// has one, its attribute list: its value if resident, else its runs.
func mftSegments(b []byte) (segs []segment, list attrList, err error) {
	flags, area, err := header(b)
	if err != nil {
		return nil, list, err
	}
	if flags&recInUse == 0 {
		return nil, list, ErrNotInUse
	}
	err = walkAttrs(area, func(a *attr) bool {
		switch {
		case a.typ == attrData && len(a.name) == 0 && a.nonRes:
			segs = append(segs, segment{vcn: a.startVCN, size: a.size, runs: slices.Clone(a.runs)})
		case a.typ == attrAttributeList && !a.nonRes:
			list = attrList{value: slices.Clone(a.value)}
		case a.typ == attrAttributeList:
			list = attrList{nonRes: true, runs: slices.Clone(a.runs), size: a.size}
		}
		return true
	})
	return segs, list, err
}

// attrList is the $ATTRIBUTE_LIST of $MFT.
type attrList struct {
	value  []byte
	nonRes bool
	runs   []byte
	size   int64
}

// maxListSize bounds a non-resident attribute list (hundreds of
// thousands of entries).
const maxListSize = 16 << 20

// readStream reads a small non-resident stream through its runlist.
func (v *Volume) readStream(runlist []byte, size int64) ([]byte, error) {
	if size <= 0 || size > maxListSize {
		return nil, fmt.Errorf("size %d: %w", size, ErrCorrupt)
	}
	runs, err := decodeRuns(runlist, 0)
	if err != nil {
		return nil, err
	}
	cs := int64(v.ClusterSize)
	want := roundUp64(size, cs)
	out := make([]byte, 0, want)
	for _, r := range runs {
		if int64(len(out)) >= want {
			break
		}
		chunk := make([]byte, min(r.length*cs, want-int64(len(out))))
		if r.lcn >= 0 {
			if _, err := v.r.ReadAt(chunk, r.lcn*cs); err != nil {
				return nil, err
			}
		}
		out = append(out, chunk...)
	}
	if int64(len(out)) < size {
		return nil, fmt.Errorf("runs shorter than %d bytes: %w", size, ErrCorrupt)
	}
	return out[:size], nil
}

// readListedSegments follows the $ATTRIBUTE_LIST of $MFT to the other
// segments of its $DATA, which extension records hold, and appends their
// runs. Those records lie in the part of the MFT already mapped.
func (v *Volume) readListedSegments(list []byte) error {
	type ref struct {
		vcn uint64
		rec uint64
	}
	var refs []ref
	for off := 0; off+0x1A <= len(list); {
		length := int(le.Uint16(list[off+4:]))
		if length < 0x1A || off+length > len(list) {
			return fmt.Errorf("ntfs: $MFT attribute list: %w", ErrCorrupt)
		}
		e := list[off : off+length]
		if le.Uint32(e) == attrData && e[6] == 0 {
			rec := le.Uint64(e[0x10:]) & (1<<48 - 1)
			if vcn := le.Uint64(e[0x08:]); vcn != 0 && rec != 0 {
				refs = append(refs, ref{vcn, rec})
			}
		}
		off += length
	}
	slices.SortFunc(refs, func(a, b ref) int { return cmpU64(a.vcn, b.vcn) })
	block := max(v.RecordSize, v.ClusterSize) // whole sectors, holding whole records
	buf := make([]byte, block)
	seen := map[uint64]bool{}
	for _, r := range refs {
		if seen[r.rec] {
			continue
		}
		seen[r.rec] = true
		off := int64(r.rec) * int64(v.RecordSize)
		start := off / int64(block) * int64(block)
		if err := v.readVirtual(buf, start); err != nil {
			return fmt.Errorf("ntfs: $MFT extension record %d: %w", r.rec, err)
		}
		segs, _, err := mftSegments(buf[off-start : off-start+int64(v.RecordSize)])
		if err != nil {
			return fmt.Errorf("ntfs: $MFT extension record %d: %w", r.rec, err)
		}
		for _, s := range segs {
			more, err := decodeRuns(s.runs, int64(s.vcn))
			if err != nil {
				return err
			}
			v.runs = append(v.runs, more...)
		}
	}
	slices.SortFunc(v.runs, func(a, b run) int { return cmpI64(a.vcn, b.vcn) })
	next := int64(0)
	for _, r := range v.runs {
		if r.vcn != next {
			return fmt.Errorf("ntfs: $MFT runs have a gap at cluster %d: %w", next, ErrCorrupt)
		}
		next += r.length
	}
	return nil
}

func cmpU64(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func cmpI64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// decodeRuns decodes a runlist that starts at cluster vcn of the stream.
func decodeRuns(b []byte, vcn int64) ([]run, error) {
	var runs []run
	if err := walkRuns(b, vcn, func(r run) { runs = append(runs, r) }); err != nil {
		return nil, err
	}
	return runs, nil
}

// walkRuns calls fn for each run of a runlist that starts at cluster vcn
// of the stream, without allocating. It stops at the first malformed run
// and reports it, after fn saw the runs before it.
func walkRuns(b []byte, vcn int64, fn func(run)) error {
	lcn := int64(0)
	n := 0
	for off := 0; off < len(b); {
		h := b[off]
		if h == 0 {
			return nil
		}
		ln, lo := int(h&0x0F), int(h>>4)
		if ln == 0 || ln > 8 || lo > 8 || off+1+ln+lo > len(b) {
			return fmt.Errorf("ntfs: runlist: %w", ErrCorrupt)
		}
		// The stream and every run end by maxClusters, so their byte
		// offsets do not wrap.
		length := int64(readUint(b[off+1 : off+1+ln]))
		if length <= 0 || length > maxClusters-vcn {
			return fmt.Errorf("ntfs: runlist length: %w", ErrCorrupt)
		}
		r := run{vcn: vcn, length: length, lcn: -1}
		if lo > 0 {
			lcn += readInt(b[off+1+ln : off+1+ln+lo])
			if lcn < 0 || lcn > maxClusters-length {
				return fmt.Errorf("ntfs: runlist cluster: %w", ErrCorrupt)
			}
			r.lcn = lcn
		}
		n++
		if n > maxMFTRuns {
			return fmt.Errorf("ntfs: runlist too long: %w", ErrCorrupt)
		}
		fn(r)
		vcn += length
		off += 1 + ln + lo
	}
	return nil
}

func readUint(b []byte) uint64 {
	var x uint64
	for _, c := range slices.Backward(b) {
		x = x<<8 | uint64(c)
	}
	return x
}

func readInt(b []byte) int64 {
	x := readUint(b)
	if n := uint(len(b)) * 8; n < 64 && x&(1<<(n-1)) != 0 {
		x |= ^uint64(0) << n // sign-extend
	}
	return int64(x)
}

func roundUp(n, to int) int { return (n + to - 1) / to * to }

// readVirtual reads len(buf) bytes at offset off of the MFT. Both must be
// multiples of the sector size for a raw volume; sparse runs read as
// zeros.
func (v *Volume) readVirtual(buf []byte, off int64) error {
	cs := int64(v.ClusterSize)
	for len(buf) > 0 {
		vcn := off / cs
		i, ok := slices.BinarySearchFunc(v.runs, vcn, func(r run, vcn int64) int {
			switch {
			case r.vcn+r.length <= vcn:
				return -1
			case r.vcn > vcn:
				return 1
			}
			return 0
		})
		if !ok {
			return fmt.Errorf("ntfs: MFT offset %d is not mapped: %w", off, ErrCorrupt)
		}
		r := v.runs[i]
		within := off - r.vcn*cs
		n := min(int64(len(buf)), r.length*cs-within)
		if n <= 0 {
			return fmt.Errorf("ntfs: MFT offset %d: %w", off, ErrCorrupt)
		}
		if r.lcn < 0 {
			clear(buf[:n])
		} else if _, err := v.r.ReadAt(buf[:n], r.lcn*cs+within); err != nil {
			return err
		}
		buf, off = buf[n:], off+n
	}
	return nil
}

// Batch is a run of consecutive records handed to ReadRecords' callback.
// Records that are free or damaged are left out; Skipped counts damaged
// ones.
type Batch struct {
	Records []Record
	First   uint64 // number of the first record in the chunk
	Count   uint64 // records the chunk covered, used or not
	Skipped int    // records skipped as damaged
}

// ReadRecords reads the whole MFT in large sequential chunks and calls fn
// with the records of each chunk, from the calling goroutine and in no
// particular order. One goroutine reads, workers (at least 1) parse. It
// stops at the first read error or when ctx is cancelled, or when fn
// returns an error, and returns it.
func (v *Volume) ReadRecords(ctx context.Context, workers int, fn func(*Batch) error) error {
	return v.readRecords(ctx, workers, false, fn)
}

// readRecords is ReadRecords; with keepRuns the records keep their
// Segments, copied out of the chunk buffer, which is reused.
func (v *Volume) readRecords(ctx context.Context, workers int, keepRuns bool, fn func(*Batch) error) error {
	workers = max(workers, 1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	chunk := int64(roundUp(chunkSize, max(v.RecordSize, v.ClusterSize)))
	total := v.MFTSize
	type job struct {
		buf []byte
		off int64
	}
	free := make(chan []byte, workers+2)
	for range workers + 2 {
		free <- make([]byte, chunk)
	}
	jobs := make(chan job, workers)
	results := make(chan *Batch, workers)
	var readErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(jobs)
		for off := int64(0); off < total; off += chunk {
			var buf []byte
			select {
			case buf = <-free:
			case <-ctx.Done():
				return
			}
			// Whole clusters, so that a raw volume can read them.
			n := min(chunk, roundUp64(total-off, int64(v.ClusterSize)))
			if err := v.readVirtual(buf[:n], off); err != nil {
				readErr = err
				cancel()
				return
			}
			select {
			case jobs <- job{buf[:n], off}:
			case <-ctx.Done():
				return
			}
		}
	})
	var parsers sync.WaitGroup
	for range workers {
		parsers.Go(func() {
			for j := range jobs {
				b := v.parseChunk(j.buf, j.off, total, keepRuns)
				free <- j.buf[:cap(j.buf)]
				select {
				case results <- b:
				case <-ctx.Done():
				}
			}
		})
	}
	go func() {
		parsers.Wait()
		close(results)
	}()
	var fnErr error
	for b := range results {
		if fnErr == nil && ctx.Err() == nil {
			if fnErr = fn(b); fnErr != nil {
				cancel()
			}
		}
	}
	wg.Wait()
	switch {
	case readErr != nil:
		return readErr
	case fnErr != nil:
		return fnErr
	}
	return ctx.Err()
}

func roundUp64(n, to int64) int64 { return (n + to - 1) / to * to }

// parseChunk parses the records of the MFT bytes buf read at offset off.
// With keepRuns the runlists of the records' segments are copied into one
// buffer of the batch (buf is reused for the next chunk), else dropped.
func (v *Volume) parseChunk(buf []byte, off, total int64, keepRuns bool) *Batch {
	rs := int64(v.RecordSize)
	first := uint64(off / rs)
	n := min(int64(len(buf)), total-off) / rs
	b := &Batch{First: first, Count: uint64(n)}
	var r Record
	var arena []byte
	for i := range n {
		err := ParseRecord(buf[i*rs:(i+1)*rs], first+uint64(i), v.ClusterSize, &r)
		switch {
		case err == nil && keepRuns:
			for k := range r.Segments {
				// Appending may move arena; earlier segments keep pointing
				// at the copy they were made in, which stays valid.
				runs := r.Segments[k].Runs[:runlistLen(r.Segments[k].Runs)]
				start := len(arena)
				arena = append(arena, runs...)
				r.Segments[k].Runs = arena[start:len(arena):len(arena)]
			}
			b.Records = append(b.Records, r)
			r.Names, r.Segments = nil, nil // the batch keeps them
		case err == nil:
			b.Records = append(b.Records, r)
			b.Records[len(b.Records)-1].Segments = nil // they point into buf
			r.Names = nil                              // the batch keeps them
		case errors.Is(err, ErrNotInUse), errors.Is(err, ErrSignature) && allZero(buf[i*rs:i*rs+4]):
			// Free, or never used (zeros past the initialized part).
		default:
			b.Skipped++
		}
	}
	return b
}

// runlistLen returns the length of the runlist at the start of b up to
// and including its terminating zero; all of b if it is malformed or has
// none (decodeRuns then reports it).
func runlistLen(b []byte) int {
	for off := 0; off < len(b); {
		h := b[off]
		if h == 0 {
			return off + 1
		}
		off += 1 + int(h&0x0F) + int(h>>4)
	}
	return len(b)
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
