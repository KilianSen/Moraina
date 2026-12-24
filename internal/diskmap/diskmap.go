// Package diskmap draws where files lie on a volume, as UltraDefrag's
// cluster map did, and measures how fragmented they are. It only reads:
// nothing here moves data.
//
// The map is built from two things, each asked of the OS:
//   - Where each file's data is: its extents, as byte ranges of the
//     volume. Windows answers FSCTL_GET_RETRIEVAL_POINTERS for any file the
//     user can open (no elevation needed for one's own files), Linux the
//     FIEMAP ioctl (ext4, XFS, Btrfs, F2FS, …).
//   - Which clusters are in use at all: the volume bitmap. Windows answers
//     FSCTL_GET_VOLUME_BITMAP to administrators. Without it (not elevated,
//     and always on Linux, which has no such call for an unprivileged
//     program) the map knows only the files of the scan, and the rest of
//     the volume is "unknown".
//
// macOS has neither: APFS keeps where blocks are to itself (and is copy on
// write, on SSDs, where a physical map would mean little). Analyze returns
// ErrUnsupported there, with a reason the UI shows.
//
// The files come from a scan, so a scan of one folder maps that folder's
// files; everything else in use is drawn as used by other files (Windows)
// or unknown (Linux).
//
// Asking one file at a time tops out at some ten thousand files a second
// on Windows, minutes for a system drive. Run as administrator on a local
// NTFS volume, Analyze reads the extents of all files from the master file
// table instead, in seconds (mft.go), and asks per file only for those it
// cannot find there.
//
// A file with several hard links is one set of extents: it is mapped once,
// at the first of its links among the files, and the others are aliases
// of it (highlighted with it, not counted again).
//
// The volume is divided into fineBuckets equal ranges, and the bytes of
// each kind (used, scanned, fragmented, shared, metadata) are summed per
// range once. Cells re-groups them for however many cells the view has
// room for. The extents themselves are kept, sorted by position, to tell
// which files lie in a cell and which cells a folder's files cover.
package diskmap

import (
	"cmp"
	"context"
	"errors"
	"log"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrUnsupported is wrapped by Analyze when the OS or filesystem cannot
// tell where files are.
var ErrUnsupported = errors.New("the disk map is not available")

// errNoBitmap marks a volume whose allocation bitmap cannot be read: the
// map then shows only the scanned files.
var errNoBitmap = errors.New("no volume bitmap")

// errOtherVolume marks a file of the scan that is on another volume than
// the one mapped (reached through a followed link, junction or crossed
// mount): its extents are places on its own volume, not on this one.
var errOtherVolume = errors.New("on another volume")

// errNoExtents marks a file with no data outside its metadata record
// (small files resident in the NTFS MFT, inline data on ext4).
var errNoExtents = errors.New("no extents")

// NoNode is the ID of a mapped file that is not a node of the scan: the
// NTFS master file table, which folder listings do not show.
const NoNode = ^uint32(0)

// fineBuckets is how many ranges the volume is summed in. Views draw at
// most this many cells.
const fineBuckets = 1 << 15

// MaxCells is the most cells Cells returns.
const MaxCells = fineBuckets

// Extent is a contiguous range of a file's data on the volume.
type Extent struct {
	Offset int64 // byte offset from the start of the volume
	Length int64
	// Shared is set for an extent other files use too (Btrfs and XFS
	// reflinks, snapshots).
	Shared bool
}

// File is a file to map.
type File struct {
	ID uint32 // the scan node, or NoNode
	// Name is the base name. Path is the whole path; when empty,
	// Input.PathOf gives it, as it is needed (paths of millions of files
	// built at once would take gigabytes).
	Name string
	Path string
	// Alloc is the space the scan found allocated, 0 if unknown or
	// counted at another hard link of the file (see hardLinks). A file
	// with less than a cluster allocated keeps its data in its metadata
	// record (NTFS resident data, ext4 inline data) and is not asked.
	Alloc int64
	// NoData marks a file the scan found has no space of its own although
	// it has data, and is not a further hard link: inline in its metadata
	// (ext4 inline data) or all holes. It is not asked, as resident files
	// are not.
	NoData bool
	// Meta marks filesystem metadata ($MFT and the other NTFS metafiles).
	Meta bool
}

// Class is what a cell shows, most important first when a cell holds
// several kinds.
type Class byte

// The cell classes, as Cells returns them.
const (
	ClassFree       Class = iota // nothing allocated
	ClassUnknown                 // no bitmap: free or used by files not scanned
	ClassUsed                    // allocated, but not by a file of the scan
	ClassFile                    // files of the scan, not fragmented
	ClassShared                  // extents shared with other files
	ClassFragmented              // a fragmented file of the scan
	ClassMeta                    // filesystem metadata
)

// Input is what Analyze maps.
type Input struct {
	// Root is any path on the volume; the volume's root is found from it.
	Root  string
	Files []File
	// PathOf returns the path of the file with the given ID, for files
	// without a Path. It is called from several goroutines at once.
	PathOf func(id uint32) string
	// Parent returns the folder holding the scan node id and id's base
	// name, ok false for RootID (the node of Root). With it, Analyze can
	// find the files in the NTFS master file table folder by folder (see
	// mft.go); nil means asking per file only.
	Parent func(id uint32) (parent uint32, name string, ok bool)
	RootID uint32
	// Workers read extents in parallel; 0 picks a number from the CPUs.
	Workers int
	// Progress is called about every Interval while Analyze runs, and once
	// at the end.
	Progress func(Progress)
	Interval time.Duration
}

// Progress tells how far Analyze is.
type Progress struct {
	// Phase is "bitmap", "mft", "files" or "done". In "mft" (reading
	// the master file table) the counts are of MFT records.
	Phase      string `json:"phase"`
	FilesDone  int    `json:"filesDone"`
	FilesTotal int    `json:"filesTotal"`
}

// Summary describes a finished (or stopped) analysis.
type Summary struct {
	// Root is the volume's root, FS its filesystem.
	Root string `json:"root"`
	FS   string `json:"fs"`
	// Total is the size of the volume, Used what is allocated (0 without
	// a bitmap), ClusterSize the allocation unit.
	Total       int64 `json:"total"`
	Used        int64 `json:"used"`
	ClusterSize int64 `json:"clusterSize"`
	HasBitmap   bool  `json:"hasBitmap"`
	// Files mapped, and their bytes on the volume.
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
	// Fragmented files (in more than one piece), their bytes, and the
	// pieces of all files together.
	Fragmented      int   `json:"fragmented"`
	FragmentedBytes int64 `json:"fragmentedBytes"`
	Fragments       int64 `json:"fragments"`
	// Percent is the share of the mapped bytes in fragmented files: the
	// measure Windows' Optimize Drives and UltraDefrag report.
	Percent float64 `json:"percent"`
	// Files skipped: no data outside their record (resident, inline),
	// could not be opened (in use, denied) or read.
	Resident   int `json:"resident"`
	Unreadable int `json:"unreadable"`
	// OtherVolume counts files of the scan on another volume (followed
	// links, junctions, crossed mounts): not on this map.
	OtherVolume int `json:"otherVolume"`
	// Method is how the extents were read: "mft" from the NTFS master
	// file table (files not found in it asked one by one), "files" one
	// file at a time.
	Method    string `json:"method"`
	ElapsedMs int64  `json:"elapsedMs"`
	Cancelled bool   `json:"cancelled"`
	// NoMapReason, when set, says why the positions read are no places on
	// the disk (Btrfs): the fragmentation figures hold, but no map should
	// be drawn from them.
	NoMapReason string `json:"noMapReason"`
}

// FileFrags is a mapped file and how many pieces it is in.
type FileFrags struct {
	ID        uint32 `json:"id"`
	Path      string `json:"path"`
	Fragments int    `json:"fragments"`
	Bytes     int64  `json:"bytes"`
}

// CellFile is a file with data in a cell.
type CellFile struct {
	FileFrags
	// InCell is how many of its bytes are in the cell.
	InCell int64 `json:"inCell"`
}

type fileRec struct {
	id    uint32
	path  string // only for files without a node ($MFT); else pathOf(id)
	meta  bool
	frags int32
	first int32 // index of its first extent in Map.extents
	count int32
	bytes int64
}

// Map is a finished analysis. It is safe for concurrent use.
type Map struct {
	summary Summary
	pathOf  func(uint32) string
	files   []fileRec
	extents []Extent
	owner   []int32 // owner[i] is the index in files of extents[i]
	byPos   []int32 // extent indices sorted by offset
	byID    []idRef // the nodes of the mapped files and their aliases, by ID

	hasBitmap bool
	bucket    int64 // bytes per fine bucket
	n         int   // fine buckets in use
	used      []int64
	file      []int64
	frag      []int64
	shared    []int64
	meta      []int64
}

// idRef ties a scan node to the mapped file whose data it is: its own, or
// that of another hard link of it.
type idRef struct {
	id uint32
	fi int32 // index in Map.files
}

// geometry is what the OS says about the volume.
type geometry struct {
	root        string // the volume's root
	fs          string
	total       int64
	clusterSize int64
	// volID identifies the volume, for telling files on other volumes
	// apart (Windows, Linux).
	volID
}

// bitmap is the volume's allocation: used clusters counted per fine
// bucket, which is bucket bytes (a whole number of clusters) wide.
type bitmap struct {
	bucket int64
	used   []int64 // used bytes per bucket
	total  int64
}

// Analyze reads where the files are and builds the map. Stopped through
// ctx, it returns what was read so far with Summary.Cancelled set and a nil
// error. It fails with ErrUnsupported (wrapped, with the reason) when the
// volume cannot be mapped.
func Analyze(ctx context.Context, in Input) (*Map, error) {
	start := time.Now()
	geo, err := volumeGeometry(in.Root)
	if err != nil {
		return nil, err
	}
	report := in.Progress
	if report == nil {
		report = func(Progress) {}
	}
	report(Progress{Phase: "bitmap", FilesTotal: len(in.Files)})
	bm, err := volumeBitmap(ctx, geo)
	if err != nil && !errors.Is(err, errNoBitmap) {
		return nil, err
	}

	if in.PathOf == nil {
		in.PathOf = func(uint32) string { return "" }
	}
	files := markMeta(in.Files, geo, in.PathOf)
	method := "files"
	extra, results, err := readMFT(ctx, files, geo, in, report)
	if err == nil {
		// The NTFS metafiles came with the MFT; files not found in it are
		// asked one by one below.
		method = "mft"
		files = append(slices.Clip(files), extra...)
	} else {
		if ctx.Err() == nil && !errors.Is(err, errNoMFT) {
			log.Printf("diskmap: reading the MFT of %s failed, asking file by file: %v", geo.root, err)
		}
		if f, ok := extraMeta(geo); ok && !slices.ContainsFunc(files, func(g File) bool { return g.Meta && samePath(g.Name, "$MFT") }) {
			files = append(slices.Clip(files), f)
		}
		results = nil
	}
	read, err := readRest(ctx, files, results, geo, in, report)
	if err != nil {
		return nil, err
	}
	recs, extents, aliases, sum := summarize(files, read)
	sum.Method = method
	m := build(geo, bm, recs, extents, aliases)
	m.pathOf = in.PathOf
	sum.Root, sum.FS = geo.root, geo.fs
	sum.Total, sum.ClusterSize = m.summary.Total, geo.clusterSize
	sum.HasBitmap, sum.Used = m.hasBitmap, m.summary.Used
	sum.ElapsedMs = time.Since(start).Milliseconds()
	sum.Cancelled = ctx.Err() != nil
	sum.NoMapReason = noMapReason(geo.fs)
	m.summary = sum
	report(Progress{Phase: "done", FilesDone: len(files), FilesTotal: len(files)})
	return m, nil
}

// noMapReason says why the extents a filesystem reports are no places on
// its disk, "" when they are. Btrfs answers FIEMAP with addresses in its
// own logical address space, which spans all its devices and is mapped to
// them through its chunk tree (RAID profiles, DUP, relocation): a file is
// still in as many pieces as reported, but where the pieces lie on the
// disk only btrfs knows (reading the chunk tree takes root).
func noMapReason(fs string) string {
	if strings.EqualFold(fs, "btrfs") {
		return "Btrfs reports where file data lies in its own address space, which spans all its devices and does not match places on the disk, so no map is drawn. The fragmentation figures are right: a file is in as many pieces as shown."
	}
	return ""
}

// readResult is what reading one file's extents gave.
type readResult struct {
	ext  []Extent
	err  error
	read bool // false when the analysis was stopped before this file
}

// readRest reads the extents of the files results has none for (all of
// them when results is nil) one file at a time, and returns the results
// of all files.
func readRest(ctx context.Context, files []File, results []readResult, geo geometry, in Input, report func(Progress)) ([]readResult, error) {
	if results == nil {
		return readExtents(ctx, files, geo, in, report)
	}
	var rest []File
	var at []int
	for i, r := range results {
		if !r.read {
			rest = append(rest, files[i])
			at = append(at, i)
		}
	}
	if len(rest) == 0 {
		return results, nil
	}
	more, err := readExtents(ctx, rest, geo, in, report)
	if err != nil {
		// Nothing more can be read file by file: keep what the MFT gave.
		return results, nil //nolint:nilerr // the files stay unread
	}
	for k, i := range at {
		results[i] = more[k]
	}
	return results, nil
}

// summarize sums up the extents read. A file whose data another file has
// too (a further hard link) becomes an alias of it: mapped and counted
// once.
func summarize(files []File, results []readResult) ([]fileRec, []Extent, []idRef, Summary) {
	var sum Summary
	recs := make([]fileRec, 0, len(files))
	var extents []Extent
	alias := hardLinks(files, results)
	recOf := map[int]int32{} // file index → rec, for the files with aliases
	for _, p := range alias {
		recOf[p] = -1
	}
	for i, r := range results {
		switch {
		case !r.read:
			continue
		case errors.Is(r.err, errNoExtents) || (r.err == nil && len(r.ext) == 0):
			sum.Resident++
			continue
		case errors.Is(r.err, errOtherVolume):
			sum.OtherVolume++
			continue
		case r.err != nil:
			sum.Unreadable++
			continue
		}
		if _, ok := alias[i]; ok {
			continue
		}
		if _, ok := recOf[i]; ok {
			recOf[i] = int32(len(recs))
		}
		rec := fileRec{
			id: files[i].ID, path: files[i].Path, meta: files[i].Meta,
			frags: int32(len(r.ext)), first: int32(len(extents)), count: int32(len(r.ext)),
		}
		for _, e := range r.ext {
			rec.bytes += e.Length
		}
		extents = append(extents, r.ext...)
		recs = append(recs, rec)
		sum.Files++
		sum.Bytes += rec.bytes
		sum.Fragments += int64(rec.frags)
		if rec.frags > 1 {
			sum.Fragmented++
			sum.FragmentedBytes += rec.bytes
		}
	}
	if sum.Bytes > 0 {
		sum.Percent = float64(sum.FragmentedBytes) * 100 / float64(sum.Bytes)
	}
	var aliases []idRef
	for i, p := range alias {
		if fi := recOf[p]; fi >= 0 && files[i].ID != NoNode {
			aliases = append(aliases, idRef{files[i].ID, fi})
		}
	}
	return recs, extents, aliases, sum
}

// hardLinks finds further hard links among the files: files whose data
// another file has too. The scan lists those with nothing allocated, as
// it counts the space at the first link, so only files with nothing
// allocated are looked for, by where their data starts (the data of two
// files never starts at the same place unless it is shared; reflinks are
// marked so and left alone). A map of every file would take hundreds of
// megabytes on a volume of millions. It returns, for each such file, the
// file to map in its place: the one the scan counted the space of if it
// is among the files, else the first link. That file is not in the map.
func hardLinks(files []File, results []readResult) map[int]int {
	first := func(i int) (int64, bool) {
		r := results[i]
		if !r.read || r.err != nil || len(r.ext) == 0 || r.ext[0].Shared {
			return 0, false
		}
		return r.ext[0].Offset, true
	}
	starts := map[int64]int{} // where the data starts → the file to map
	for i, f := range files {
		if off, ok := first(i); ok && f.Alloc == 0 {
			if _, seen := starts[off]; !seen {
				starts[off] = i
			}
		}
	}
	if len(starts) == 0 {
		return nil
	}
	for i, f := range files {
		if off, ok := first(i); ok && f.Alloc != 0 {
			if p, found := starts[off]; found && files[p].Alloc == 0 {
				starts[off] = i
			}
		}
	}
	alias := map[int]int{}
	for i, f := range files {
		if off, ok := first(i); ok && f.Alloc == 0 {
			if p := starts[off]; p != i {
				alias[i] = p
			}
		}
	}
	return alias
}

// readExtents reads the extents of the files with a pool of workers,
// reporting progress every interval. It fails with ErrUnsupported when no
// file could be asked because the filesystem does not answer.
func readExtents(ctx context.Context, files []File, geo geometry, in Input, report func(Progress)) ([]readResult, error) {
	workers := in.Workers
	if workers <= 0 {
		workers = min(max(runtime.NumCPU(), 4), 16)
	}
	interval := in.Interval
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	results := make([]readResult, len(files))
	var next, done, unsupported atomic.Int64
	var firstUnsupported atomic.Pointer[error]
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(files) {
					return
				}
				f := files[i]
				if noData(f, geo) {
					results[i] = readResult{nil, errNoExtents, true}
					done.Add(1)
					continue
				}
				path := f.Path
				if path == "" {
					path = in.PathOf(f.ID)
				}
				ext, err := fileExtents(path, geo)
				if errors.Is(err, ErrUnsupported) {
					unsupported.Add(1)
					firstUnsupported.CompareAndSwap(nil, &err)
				}
				results[i] = readResult{merge(ext), err, true}
				done.Add(1)
			}
		})
	}
	stop := make(chan struct{})
	var ticker sync.WaitGroup
	ticker.Go(func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				report(Progress{Phase: "files", FilesDone: int(done.Load()), FilesTotal: len(files)})
			}
		}
	})
	wg.Wait()
	close(stop)
	ticker.Wait()
	if n := unsupported.Load(); n > 0 && n == done.Load() {
		return nil, *firstUnsupported.Load()
	}
	return results, nil
}

// noData reports whether the scan already tells that the file has no
// extents: less than a cluster allocated (resident in the NTFS MFT), or
// nothing although it has data, and not as a further hard link (NoData).
func noData(f File, geo geometry) bool {
	return (f.Alloc > 0 && f.Alloc < geo.clusterSize) || (f.Alloc == 0 && f.NoData)
}

// merge joins extents that follow each other on the volume (filesystems
// report long runs in pieces: ext4 at most 128 MiB per extent) and drops
// empty ones. What remains are the file's fragments.
func merge(ext []Extent) []Extent {
	out := ext[:0]
	for _, e := range ext {
		if !validExtent(e) {
			continue
		}
		if k := len(out) - 1; k >= 0 && out[k].Offset+out[k].Length == e.Offset && out[k].Shared == e.Shared {
			out[k].Length += e.Length
			continue
		}
		out = append(out, e)
	}
	return out
}

// build sums the extents and the bitmap per fine bucket and indexes the
// extents.
func build(geo geometry, bm *bitmap, recs []fileRec, extents []Extent, aliases []idRef) *Map {
	total := geo.total
	if bm != nil {
		total = bm.total
	}
	if total <= 0 {
		// The size is not known: the extents tell how far the map goes.
		for _, e := range extents {
			total = max(total, e.Offset+e.Length)
		}
	}
	// Extents past the end of the volume (a damaged record, or positions
	// that are no places on the disk) are left off the map rather than
	// stretch it.
	total = max(total, 1)
	m := &Map{files: recs, extents: extents}
	if bm != nil {
		m.bucket = bm.bucket
	} else {
		m.bucket = max((total+fineBuckets-1)/fineBuckets, 1)
	}
	m.n = int(min((total+m.bucket-1)/m.bucket, fineBuckets))
	m.summary.Total = total
	m.used = make([]int64, m.n)
	m.file = make([]int64, m.n)
	m.frag = make([]int64, m.n)
	m.shared = make([]int64, m.n)
	m.meta = make([]int64, m.n)
	if bm != nil {
		m.hasBitmap = true
		copy(m.used, bm.used)
		for _, u := range bm.used {
			m.summary.Used += u
		}
	}

	m.owner = make([]int32, len(extents))
	for fi := range recs {
		r := &recs[fi]
		if r.id != NoNode {
			m.byID = append(m.byID, idRef{r.id, int32(fi)})
		}
		for k := r.first; k < r.first+r.count; k++ {
			m.owner[k] = int32(fi)
			e := extents[k]
			dst := m.file
			switch {
			case r.meta:
				dst = m.meta
			case e.Shared:
				dst = m.shared
			case r.frags > 1:
				dst = m.frag
			}
			m.spread(dst, e.Offset, e.Length)
		}
	}
	m.byID = append(m.byID, aliases...)
	slices.SortFunc(m.byID, func(a, b idRef) int { return cmp.Compare(a.id, b.id) })
	m.byPos = make([]int32, len(extents))
	for i := range m.byPos {
		m.byPos[i] = int32(i)
	}
	slices.SortFunc(m.byPos, func(a, b int32) int { return cmp.Compare(extents[a].Offset, extents[b].Offset) })
	return m
}

// validExtent reports whether e is a range of a volume: a damaged runlist
// or a filesystem answering FIEMAP with a physical position of 2^63 or
// more would give a negative offset, which would index the buckets
// below 0.
func validExtent(e Extent) bool {
	return e.Offset >= 0 && e.Length > 0 && e.Offset <= math.MaxInt64-e.Length
}

// spread adds the bytes of [off, off+n) to the fine buckets they fall in.
func (m *Map) spread(dst []int64, off, n int64) {
	if !validExtent(Extent{Offset: off, Length: n}) {
		return
	}
	end := off + n
	for off < end {
		b := off / m.bucket
		if b >= int64(m.n) {
			return
		}
		next := min((b+1)*m.bucket, end)
		dst[b] += next - off
		off = next
	}
}

// Summary returns the totals of the analysis.
func (m *Map) Summary() Summary { return m.summary }

// cellRange returns the fine buckets cell i of n covers (n <= m.n, so
// every cell has at least one).
func (m *Map) cellRange(i, n int) (int, int) {
	return i * m.n / n, (i + 1) * m.n / n
}

func clampCells(n, fine int) int {
	return min(max(n, 1), fine)
}

// Cells returns the class of each of n cells (at most MaxCells, and at
// most one per fine bucket: a small volume may give fewer).
func (m *Map) Cells(n int) []byte {
	n = clampCells(n, m.n)
	out := make([]byte, n)
	for i := range out {
		lo, hi := m.cellRange(i, n)
		var used, file, frag, shared, meta int64
		for b := lo; b < hi; b++ {
			used += m.used[b]
			file += m.file[b]
			frag += m.frag[b]
			shared += m.shared[b]
			meta += m.meta[b]
		}
		switch {
		case meta > 0:
			out[i] = byte(ClassMeta)
		case frag > 0:
			out[i] = byte(ClassFragmented)
		case shared > 0:
			out[i] = byte(ClassShared)
		case file > 0:
			out[i] = byte(ClassFile)
		case !m.hasBitmap:
			out[i] = byte(ClassUnknown)
		case used > 0:
			out[i] = byte(ClassUsed)
		default:
			out[i] = byte(ClassFree)
		}
	}
	return out
}

// Buckets returns how many fine buckets the volume is summed in and how
// many bytes each is wide: cell i of n covers buckets i*buckets/n up to
// (i+1)*buckets/n (integer division), so cells differ by a bucket in
// width. CellBytes gives the same ranges.
func (m *Map) Buckets() (int, int64) { return m.n, m.bucket }

// CellCount returns how many cells Cells(n) returns.
func (m *Map) CellCount(n int) int { return clampCells(n, m.n) }

// CellBytes returns the byte range of the volume cell i of n covers.
func (m *Map) CellBytes(i, n int) (int64, int64) {
	n = clampCells(n, m.n)
	lo, hi := m.cellRange(i, n)
	return int64(lo) * m.bucket, min(int64(hi)*m.bucket, m.summary.Total)
}

// overlapping calls fn for each extent that overlaps [lo, hi), in order of
// position.
func (m *Map) overlapping(lo, hi int64, fn func(k int32, from, to int64)) {
	// The first extent starting at or after lo, then back over those that
	// start before lo and may reach into the range. Extents of different
	// files do not overlap except shared ones, so a short look back is
	// enough; shared extents further back are missed at worst.
	i := sort.Search(len(m.byPos), func(j int) bool { return m.extents[m.byPos[j]].Offset >= lo })
	for back := i - 1; back >= 0 && back >= i-64; back-- {
		e := m.extents[m.byPos[back]]
		if e.Offset+e.Length > lo {
			fn(m.byPos[back], lo, min(e.Offset+e.Length, hi))
		}
	}
	for ; i < len(m.byPos); i++ {
		e := m.extents[m.byPos[i]]
		if e.Offset >= hi {
			return
		}
		fn(m.byPos[i], e.Offset, min(e.Offset+e.Length, hi))
	}
}

// CellFiles returns the files with data in cell i of n, the most bytes in
// the cell first, at most limit of them, and how many there are in all.
// keep, if not nil, says which files (by ID) to list: those still in the
// scan's tree.
func (m *Map) CellFiles(i, n, limit int, keep func(id uint32) bool) ([]CellFile, int) {
	lo, hi := m.CellBytes(i, n)
	in := map[int32]int64{}
	m.overlapping(lo, hi, func(k int32, from, to int64) {
		in[m.owner[k]] += to - from
	})
	out := make([]CellFile, 0, len(in))
	for fi, b := range in {
		if keep != nil && !keep(m.files[fi].id) {
			continue
		}
		out = append(out, CellFile{FileFrags: m.frags(fi), InCell: b})
	}
	slices.SortFunc(out, func(a, b CellFile) int {
		if a.InCell != b.InCell {
			return cmp.Compare(b.InCell, a.InCell)
		}
		return cmp.Compare(a.Path, b.Path)
	})
	total := len(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, total
}

func (m *Map) frags(fi int32) FileFrags {
	r := m.files[fi]
	path := r.path
	if path == "" && m.pathOf != nil {
		path = m.pathOf(r.id)
	}
	return FileFrags{ID: r.id, Path: path, Fragments: int(r.frags), Bytes: r.bytes}
}

// MostFragmented returns the files in the most pieces, at most limit.
// keep, if not nil, says which files (by ID) to list.
func (m *Map) MostFragmented(limit int, keep func(id uint32) bool) []FileFrags {
	var idx []int32
	for fi := range m.files {
		if m.files[fi].frags > 1 && (keep == nil || keep(m.files[fi].id)) {
			idx = append(idx, int32(fi))
		}
	}
	slices.SortFunc(idx, func(a, b int32) int {
		fa, fb := m.files[a], m.files[b]
		if fa.frags != fb.frags {
			return cmp.Compare(fb.frags, fa.frags)
		}
		return cmp.Compare(fb.bytes, fa.bytes)
	})
	if limit > 0 && len(idx) > limit {
		idx = idx[:limit]
	}
	out := make([]FileFrags, len(idx))
	for i, fi := range idx {
		out[i] = m.frags(fi)
	}
	return out
}

// Highlight returns, for each of n cells, 1 if a file with one of the IDs
// has data in it, else 0.
func (m *Map) Highlight(ids []uint32, n int) []byte {
	n = clampCells(n, m.n)
	out := make([]byte, n)
	for _, id := range ids {
		for _, ref := range m.filesOf(id) {
			r := m.files[ref.fi]
			for k := r.first; k < r.first+r.count; k++ {
				e := m.extents[k]
				m.markCells(out, e.Offset, e.Offset+e.Length)
			}
		}
	}
	return out
}

// markCells sets the cells (of len(out)) that [lo, hi) touches.
func (m *Map) markCells(out []byte, lo, hi int64) {
	if lo >= int64(m.n)*m.bucket || hi <= lo || hi <= 0 {
		return // past the end of the map, or before its start
	}
	lo = max(lo, 0)
	n := len(out)
	bLo := int(min(lo/m.bucket, int64(m.n-1)))
	bHi := int(min((hi-1)/m.bucket, int64(m.n-1)))
	// Cell i covers fine buckets [i*m.n/n, (i+1)*m.n/n): the cell of
	// bucket b is the largest i with i*m.n/n <= b.
	cLo, cHi := cellOf(bLo, m.n, n), cellOf(bHi, m.n, n)
	for c := cLo; c <= cHi && c < n; c++ {
		out[c] = 1
	}
}

func cellOf(b, fine, n int) int {
	c := (b*n + n - 1) / fine
	for c > 0 && c*fine/n > b {
		c--
	}
	for c+1 < n && (c+1)*fine/n <= b {
		c++
	}
	return c
}

// Mapped reports whether the data of the file with the given ID was
// mapped (with it, or with another hard link of it).
func (m *Map) Mapped(id uint32) bool { return len(m.filesOf(id)) > 0 }

// filesOf returns the mapped files whose data is that of the node id:
// the node's own, or another hard link's.
func (m *Map) filesOf(id uint32) []idRef {
	i := sort.Search(len(m.byID), func(j int) bool { return m.byID[j].id >= id })
	j := i
	for j < len(m.byID) && m.byID[j].id == id {
		j++
	}
	return m.byID[i:j]
}

// markMeta marks the filesystem's own files among those of the scan: on
// NTFS, the $ files in the volume's root and in $Extend (which an MFT scan
// lists). Only names starting with $ are looked at, so few paths are
// built. The files are copied only if one is marked.
func markMeta(files []File, geo geometry, pathOf func(uint32) string) []File {
	out := files
	copied := false
	for i, f := range files {
		if f.Meta || len(f.Name) < 2 || f.Name[0] != '$' {
			continue
		}
		path := f.Path
		if path == "" {
			path = pathOf(f.ID)
		}
		dir := filepath.Dir(path)
		if !samePath(withSep(dir), withSep(geo.root)) && !samePath(filepath.Base(dir), "$Extend") {
			continue
		}
		if !copied {
			out = slices.Clone(files)
			copied = true
		}
		out[i].Meta = true
	}
	return out
}

func withSep(p string) string {
	return strings.TrimSuffix(p, string(filepath.Separator)) + string(filepath.Separator)
}
