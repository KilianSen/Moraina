package diskmap

// Reading the extents of all files from the NTFS master file table.
//
// FSCTL_GET_RETRIEVAL_POINTERS answers for one file at a time, opened by
// path: some ten thousand files a second however many workers ask, three
// minutes for a system drive of 3.5 million files. The MFT holds the same
// runlists for every file and is read whole in seconds, which the MFT scan
// (internal/scan/mft.go) already does with internal/ntfs. Run as
// administrator on a local NTFS volume, Analyze reads it once more here,
// keeping the runlists this time (ntfs.Table.Extents), and finds the files
// of the scan in it.
//
// The scan's nodes do not keep their MFT record numbers (the scan may not
// have come from the MFT at all, or from an earlier run), so the files are
// found by name: each file's folder is found from the scan root down, one
// folder at a time, through the MFT's folder index (ntfs.Dirs), and then
// the file in it. Found folders are remembered by node, so every folder is
// looked up once, and no path is ever built. Names are matched exactly as
// stored, as listings return them (in case-sensitive folders "a" and "A"
// are two files); only the scan root's own path, which the user may have
// typed in another case, is matched ignoring case, as Windows does.
//
// What is not found falls back to the per-file path, or ends up
// unreadable as before: files created or renamed since the scan (their
// record is under another name, or the scan has not seen them), files the
// MFT holds in a damaged record, and everything when the scan root itself
// cannot be found (it lies behind a junction, say). A record found for a
// node that is now another kind of thing (a folder where the scan saw a
// file) counts as not found. Data changed since the scan is mapped as it
// is now, as the per-file path does.
//
// Hard links are one record under several names: each link finds the
// same record and the same runs, and summarize maps them once, at the
// file the scan counted the space of, the others becoming aliases that
// highlight with it.
//
// The metafiles go in as metadata: those the scan lists (an MFT scan of a
// volume's root shows $MFT, $LogFile, $Extend\$UsnJrnl, …) with all their
// data streams (the journal's space is in $UsnJrnl:$J), and the others,
// which folder listings hide, as files without a node. That replaces
// extraMeta, which can only add $MFT.
//
// Anything that keeps the MFT from being read (not administrator, not
// NTFS, not a local disk, a read error, a damaged boot sector, a scan root
// not in the MFT) makes Analyze ask file by file instead, as it did
// before; so does cancelling, which then stops that too.
//
// Memory: the table is the MFT scan's, 56 bytes per record and 32 plus
// the name per name, and keeping the runlists adds 4 bytes per record and
// about 13 to 20 per file with data outside its record (ntfs/extents.go).
// The folder index takes 8 bytes per name and 4 per record (the scan's
// takes 24 and 4), and finding the files 4 bytes per file and a map entry
// per folder. That is about 135 bytes per record in all, some 600 MB for a
// volume of 4.5 million records: what the MFT scan takes at its peak. It
// is all freed before the map is built; the extents themselves cost what
// they cost read file by file.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"moraina/internal/fsutil"
	"moraina/internal/ntfs"
)

// errNoMFT marks a volume whose MFT cannot be read at all (not NTFS, not
// administrator, no tree to match): not worth a log line.
var errNoMFT = errors.New("the master file table cannot be read")

// noRec is a node not found in the MFT.
const noRec = ^uint32(0)

// openVolumeHook opens the volume for reading its MFT; tests replace it to
// read an image.
var openVolumeHook = openVolume

// readMFT reads the extents of the files from the MFT. It returns the
// metafiles to add to files and the results of files and those (files
// not found read false), or an error if the MFT could not be used at all.
func readMFT(ctx context.Context, files []File, geo geometry, in Input, report func(Progress)) ([]File, []readResult, error) {
	if in.Parent == nil || !strings.EqualFold(geo.fs, "NTFS") {
		return nil, nil, errNoMFT
	}
	rel, err := rootRel(in.Root, geo.root)
	if err != nil {
		return nil, nil, err
	}
	r, closeVol, err := openVolumeHook(ctx, geo)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", errNoMFT, err)
	}
	defer closeVol()
	vol, err := ntfs.Open(r)
	if err != nil {
		return nil, nil, err
	}
	if int64(vol.ClusterSize) != geo.clusterSize {
		return nil, nil, fmt.Errorf("the MFT has %d-byte clusters, the volume %d", vol.ClusterSize, geo.clusterSize)
	}
	report(Progress{Phase: "mft", FilesTotal: int(vol.Records())})
	// The table reports every chunk of 4 MiB, a thousand times on a big
	// MFT: pass it on at the interval the per-file path reports at.
	interval := in.Interval
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	last := time.Now()
	tab, err := vol.ReadTableRuns(ctx, func(done, total uint64) {
		if now := time.Now(); now.Sub(last) >= interval || done == total {
			last = now
			report(Progress{Phase: "mft", FilesDone: int(done), FilesTotal: int(total)})
		}
	})
	if err != nil {
		return nil, nil, err
	}
	// The extents are checked against the size of the filesystem as its
	// boot sector gives it: the size Windows reports to a user may be cut
	// down by a disk quota.
	if vol.Size > 0 {
		geo.total = vol.Size
	}
	dirs := tab.Dirs()
	recs, err := matchFiles(ctx, tab, dirs, files, in, rel)
	if err != nil {
		return nil, nil, err
	}
	extra, results := mftExtents(tab, dirs, files, recs, geo)
	return extra, results, nil
}

// rootRel returns the path components of the scan root below the volume
// root as the MFT names them: a root given with short (8.3) names
// (C:\PROGRA~1) is made long first.
func rootRel(root, volRoot string) ([]string, error) {
	return relPath(fsutil.LongForm(root), volRoot)
}

// relPath returns the path components of root below the volume root.
func relPath(root, volRoot string) ([]string, error) {
	r := filepath.Clean(root)
	v := strings.TrimSuffix(filepath.Clean(volRoot), string(filepath.Separator))
	if len(r) < len(v) || !samePath(r[:len(v)], v) {
		return nil, fmt.Errorf("%s is not below its volume root %s", root, volRoot)
	}
	rest := strings.Trim(r[len(v):], string(filepath.Separator))
	if rest == "" {
		return nil, nil
	}
	return strings.Split(rest, string(filepath.Separator)), nil
}

// matchFiles finds the record of every file (noRec where it finds none).
// rel is the scan root below the volume root.
func matchFiles(ctx context.Context, tab *ntfs.Table, dirs *ntfs.Dirs, files []File, in Input, rel []string) ([]uint32, error) {
	root := uint32(ntfs.RootRecord)
	for _, name := range rel {
		rec, ok := dirs.LookupFold(root, name)
		if !ok || !plainDir(tab, rec) {
			return nil, fmt.Errorf("the scan root's folder %q is not a plain folder in the MFT", name)
		}
		root = rec
	}
	m := matcher{tab: tab, dirs: dirs, parent: in.Parent, dir: map[uint32]uint32{in.RootID: root}}
	recs := make([]uint32, len(files))
	for i, f := range files {
		if i%(1<<16) == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		recs[i] = m.file(f)
	}
	return recs, nil
}

// plainDir reports whether rec is a folder that is not a link.
func plainDir(tab *ntfs.Table, rec uint32) bool {
	f := &tab.Files[rec]
	return f.InUse() && f.IsDir() && !f.IsLink()
}

// matcher finds scan nodes in the MFT.
type matcher struct {
	tab    *ntfs.Table
	dirs   *ntfs.Dirs
	parent func(uint32) (uint32, string, bool)
	dir    map[uint32]uint32 // folder node → record, noRec if not found
	chain  []step
}

type step struct {
	id   uint32
	name string
}

// maxDepth bounds the folders above a node, against a tree that loops.
const maxDepth = 4096

// file returns the record of a file of the scan, or noRec.
func (m *matcher) file(f File) uint32 {
	if f.ID == NoNode {
		return noRec
	}
	p, name, ok := m.parent(f.ID)
	if !ok {
		return noRec
	}
	if f.Name != "" {
		name = f.Name
	}
	d := m.folder(p)
	if d == noRec {
		return noRec
	}
	rec, ok := m.dirs.Lookup(d, name)
	if !ok || m.tab.Files[rec].IsDir() || !m.tab.Files[rec].InUse() {
		return noRec
	}
	return rec
}

// folder returns the record of the folder node id, finding the folders
// above it that are not known yet from the nearest known one down.
func (m *matcher) folder(id uint32) uint32 {
	m.chain = m.chain[:0]
	rec, known := m.dir[id]
	for !known {
		p, name, ok := m.parent(id)
		if !ok || len(m.chain) >= maxDepth {
			// Not below the scan root: unknown.
			rec = noRec
			break
		}
		m.chain = append(m.chain, step{id, name})
		id = p
		rec, known = m.dir[id]
	}
	for _, s := range slices.Backward(m.chain) {
		if rec != noRec {
			next, ok := m.dirs.Lookup(rec, s.name)
			rec = noRec
			if ok && plainDir(m.tab, next) {
				rec = next
			}
		}
		m.dir[s.id] = rec
	}
	return rec
}

// mftExtents decodes the extents of the files found and adds the
// metafiles no file of the scan stands for. Files not found are left
// unread, for the per-file path, and so are files whose runlist cannot be
// decoded (damaged, or changed while the MFT was read): asked by path,
// the filesystem may still tell where they are.
func mftExtents(tab *ntfs.Table, dirs *ntfs.Dirs, files []File, recs []uint32, geo geometry) ([]File, []readResult) {
	results := make([]readResult, len(files))
	cs := geo.clusterSize
	var runs []ntfs.Run
	decode := func(rec uint32, all bool) readResult {
		var err error
		runs, err = tab.Extents(rec, all, runs[:0])
		if err != nil {
			return readResult{}
		}
		if len(runs) == 0 {
			return readResult{err: errNoExtents, read: true}
		}
		ext := make([]Extent, len(runs))
		for k, r := range runs {
			e, ok := runExtent(r, cs, geo.total)
			if !ok {
				return readResult{} // damaged
			}
			ext[k] = e
		}
		return readResult{ext: merge(ext), read: true}
	}
	found := map[uint32]bool{} // metafile records a file of the scan stands for
	for i, f := range files {
		rec := recs[i]
		if rec == noRec {
			continue
		}
		meta := f.Meta || rec < ntfs.FirstUserRecord
		if meta {
			found[rec] = true
		}
		// Metafiles keep their space in named streams too, files the
		// Windows Overlay Filter compressed in WofCompressedData.
		results[i] = decode(rec, meta || tab.Files[rec].Tag == wofTag)
	}

	var extra []File
	for _, mf := range metafiles(tab, dirs, geo.root) {
		if found[mf.rec] {
			continue
		}
		found[mf.rec] = true
		if r := decode(mf.rec, true); r.read && r.err == nil {
			extra = append(extra, File{ID: NoNode, Name: filepath.Base(mf.path), Path: mf.path, Meta: true})
			results = append(results, r)
		}
	}
	return extra, results
}

// metafile is an NTFS metafile and its path.
type metafile struct {
	rec  uint32
	path string
}

// extendRecord is the record of $Extend, the folder of the later
// metafiles ($UsnJrnl, $ObjId, $Quota, $Reparse, $RmMetadata\…).
const extendRecord = 11

// metafiles lists the NTFS metafiles below the volume root volRoot: the
// files of the first records ($MFT, $LogFile, $Bitmap, …) and those in
// $Extend and its folders. The folders are walked breadth first, the
// visited set guarding against a damaged index that loops.
func metafiles(tab *ntfs.Table, dirs *ntfs.Dirs, volRoot string) []metafile {
	root := strings.TrimSuffix(volRoot, string(filepath.Separator)) + string(filepath.Separator)
	var out []metafile
	for rec := range uint32(min(len(tab.Files), ntfs.FirstUserRecord)) {
		if f := &tab.Files[rec]; !f.InUse() || f.IsDir() {
			continue
		}
		tab.Names(rec, func(n ntfs.NameRef) {
			if n.Parent == ntfs.RootRecord {
				out = append(out, metafile{rec, root + n.Name})
			}
		})
	}
	if len(tab.Files) <= extendRecord || !plainDir(tab, extendRecord) {
		return out
	}
	queue := []metafile{{extendRecord, root + "$Extend"}}
	seen := map[uint32]bool{extendRecord: true}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		dirs.Each(d.rec, func(name string, rec uint32) {
			p := d.path + string(filepath.Separator) + name
			switch {
			case plainDir(tab, rec) && !seen[rec]:
				seen[rec] = true
				queue = append(queue, metafile{rec, p})
			case !tab.Files[rec].IsDir():
				out = append(out, metafile{rec, p})
			}
		})
	}
	return out
}

// wofTag is the reparse tag of files compressed by the Windows Overlay
// Filter (CompactOS, compact /exe), whose data is in the named stream
// WofCompressedData while the unnamed one is empty and sparse.
const wofTag = 0x80000017

// runExtent turns a run of clusters into an extent of bytes, ok false
// when it cannot be on the volume: LCNs and lengths are bounded at 2^48
// clusters, which times a cluster of 64 KiB or more no longer fits an
// int64, so the products are checked before they are taken rather than
// after (a wrapped one could pass the past-the-end check).
func runExtent(r ntfs.Run, cs, total int64) (Extent, bool) {
	if cs <= 0 || r.LCN < 0 || r.Length <= 0 || r.LCN > math.MaxInt64/cs || r.Length > math.MaxInt64/cs {
		return Extent{}, false
	}
	e := Extent{Offset: r.LCN * cs, Length: r.Length * cs}
	if !validExtent(e) || (total > 0 && e.Offset > total-e.Length) {
		return Extent{}, false // past the end of the volume
	}
	return e, true
}
