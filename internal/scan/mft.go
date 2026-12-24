package scan

// Reading the tree from the NTFS master file table.
//
// On Windows, run as administrator, a local NTFS volume can be opened raw
// (\\.\C:) and its MFT read front to back in large sequential chunks:
// every file and folder of the volume, with names, parents, sizes, times
// and attributes, in seconds instead of the minutes that listing millions
// of folders one by one takes. startMFT tries that and falls back to the
// folder lister whenever it cannot: not elevated (opening the volume is
// denied), another filesystem, a network drive, an option the MFT path
// does not honour, or any error while reading. Progress.Method tells which
// one ran.
//
// The scan has two phases. Reading parses the MFT into an ntfs.Table (one
// small entry per record, names chained per record); Progress reports the
// share of records read in Current. Building then walks the table from
// the scan root down, creating the same Nodes the lister would (only for
// the subtree scanned: a subfolder scan still reads the whole MFT but
// builds just its part), applying the cleanup rules folder by folder, and
// computing the totals bottom-up. The finished tree is published at once,
// so queries during the scan see an empty root and then the whole tree.
//
// Semantics match the Windows lister (list_windows.go) so that both give
// the same totals:
//   - Sizes are those of the unnamed data stream; alternate data streams
//     are not counted, as a directory listing does not report them. The
//     allocation is what the listing reports, replaced like the lister does
//     by what GetCompressedFileSize would return for compressed and sparse
//     files (the clusters actually allocated) and for files compressed by
//     the Windows Overlay Filter (the size of their WofCompressedData
//     stream). Resident data counts its size rounded up to 8 bytes.
//   - A file with several hard links is listed in every folder, its
//     allocation counted once (at the first link the walk meets).
//   - Reparse points that point elsewhere (symlinks, junctions, mount
//     points) are links and never followed; their targets come from the
//     reparse data. Cloud placeholders get flagCloud; cloud folders whose
//     listing is not local are not descended into.
//   - Folders count 0 bytes, as listings report them.
//   - Hidden and system files and folders get flagHidden, as the lister's
//     entries do from the same attributes.
//   - Excluded names and paths (Options.Exclude) are matched per folder like
//     the lister does: excluded files and links are left out, excluded
//     folders listed with flagExcluded but neither read nor counted.
//   - The cleanup rules are the scan's (Options.Rules, through the tree),
//     so disabled and user rules apply as when listing.
//
// Unlike the lister, a scan of a volume's root also shows the NTFS
// metafiles under it ($MFT, $LogFile, $Bitmap, $Extend\$UsnJrnl, …), which
// directory listings hide but which take real space (the MFT alone is
// gigabytes on a system drive). For them, named streams such as $UsnJrnl's
// $J and $Secure's $SDS are counted too (allocated size for both size and
// allocation: $J is sparse and logically huge), as that is where their
// space is.
//
// Memory: the table takes 56 bytes per MFT record and 32 bytes plus the
// name itself per name, and the folder index 24 bytes per name and 4 per
// record: about 600 MB at the peak for a volume of 4.5 million records,
// freed once the tree is built (the names are shared with the tree, which
// itself costs what the lister's does).
//
// Options the MFT path cannot honour make it fall back (see mftUsable):
// the standard-library lister, a test lister, FollowLinks (link targets
// may lie on other volumes, and following needs the loop checks of
// follow.go) and ReadCloud (a cloud folder's listing is not in the MFT
// until it is downloaded, which only listing it does). Options added later
// must either be applied in buildMFT (paths are known per folder,
// attributes per file) or be added to mftUsable as a reason to fall back.

import (
	"errors"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"diskvis/internal/ntfs"
	"diskvis/internal/patterns"
)

// Method selects how a scan reads the tree.
type Method string

const (
	// MethodAuto reads the MFT when it can, else lists folders.
	MethodAuto Method = ""
	// MethodMFT reads the NTFS master file table; Start fails if it cannot
	// (a read error later still falls back to listing).
	MethodMFT Method = "mft"
	// MethodListing lists folder by folder.
	MethodListing Method = "listing"
)

// ParseMethod maps "auto", "mft" and "listing" to a Method.
func ParseMethod(s string) (Method, error) {
	switch s {
	case "", "auto":
		return MethodAuto, nil
	case "mft":
		return MethodMFT, nil
	case "listing":
		return MethodListing, nil
	}
	return MethodAuto, fmt.Errorf("unknown scan method %q (auto, mft or listing)", s)
}

// ErrMFTUnavailable is returned by Start for MethodMFT when the MFT cannot
// be read (not elevated, not NTFS, not Windows…).
var ErrMFTUnavailable = errors.New("the master file table cannot be read")

// mftState is what a Scan knows about its MFT reading.
type mftState struct {
	active atomic.Bool // the tree is being or was read from the MFT
	// fallback holds why the MFT was not used or failed, if it was tried.
	fallback atomic.Pointer[string]
}

func (m *mftState) methodName() string {
	if m.active.Load() {
		return string(MethodMFT)
	}
	return string(MethodListing)
}

// MFTFallback returns why the MFT was not used, or failed and the scan
// went on by listing folders; "" if it was used or never tried.
func (s *Scan) MFTFallback() string {
	if p := s.mft.fallback.Load(); p != nil {
		return *p
	}
	return ""
}

// mftSource is an opened volume and where the scan root lies on it.
type mftSource struct {
	r      io.ReaderAt
	close  func()
	device string   // for messages
	rel    []string // the scan root's path below the volume root
	// flush, if set, writes out what the volume has in the cache only,
	// before the table is read. It can take long (much unwritten data),
	// so it runs on the scan's goroutine, not in Start.
	flush func()
}

// autoMFTRoot reports whether MethodAuto reads root from the MFT: only a
// whole volume. The MFT describes the whole volume and is read whole, which
// takes seconds on a big disk, while listing a folder takes milliseconds to
// a few seconds; for a folder MethodMFT forces it. Tests reading images
// replace it.
var autoMFTRoot = isVolumeRoot

// openMFTHook opens the volume of a scan root; tests replace it to read
// an image.
var openMFTHook = openMFT

// mftUsable reports whether the options allow reading the MFT.
func mftUsable(o *Options, testLister bool) bool {
	return o.Method != MethodListing && !o.StdLister && !testLister && !o.FollowLinks && !o.ReadCloud
}

// startMFT starts reading the tree from the MFT if the options and the
// volume of abs allow it, and reports whether it did. testLister is set
// when a test replaced the lister. With MethodMFT, not
// being able to is an error.
func (s *Scan) startMFT(abs string, testLister bool) (bool, error) {
	if !mftUsable(&s.opts, testLister) {
		if s.opts.Method == MethodMFT {
			return false, fmt.Errorf("%w: the options need the folder lister", ErrMFTUnavailable)
		}
		return false, nil
	}
	if s.opts.Method == MethodAuto && !autoMFTRoot(abs) {
		return false, nil
	}
	src, err := openMFTHook(abs)
	if err != nil {
		if s.opts.Method == MethodMFT {
			return false, fmt.Errorf("%w: %w", ErrMFTUnavailable, err)
		}
		s.setFallback(err)
		return false, nil
	}
	s.mft.active.Store(true)
	go s.runMFT(src)
	return true, nil
}

func (s *Scan) setFallback(err error) {
	msg := err.Error()
	s.mft.fallback.Store(&msg)
}

// runMFT reads the MFT and builds the tree; on an error it falls back to
// listing.
func (s *Scan) runMFT(src *mftSource) {
	if src.flush != nil {
		flushing := "Writing out the volume's cache"
		s.current.Store(&flushing)
		src.flush()
	}
	err := s.readMFT(src)
	src.close()
	switch {
	case err == nil:
		s.stop(false)
		close(s.idle)
	case s.ctx.Err() != nil:
		close(s.idle) // cancelled: Cancel stopped the scan
	default:
		log.Printf("scan: reading the MFT of %s failed, listing folders instead: %v", src.device, err)
		s.setFallback(err)
		s.mft.active.Store(false)
		s.files.Store(0)
		s.dirs.Store(0)
		s.errs.Store(0)
		s.bytes.Store(0)
		s.alloc.Store(0)
		s.startListing()
	}
}

// readMFT reads the table and builds the tree from it.
func (s *Scan) readMFT(src *mftSource) error {
	reading := "Reading the master file table"
	s.current.Store(&reading)
	vol, err := ntfs.Open(src.r)
	if err != nil {
		return err
	}
	tab, err := vol.ReadTable(s.ctx, func(done, total uint64) {
		msg := fmt.Sprintf("Reading the master file table: %d%% of %d records", done*100/max(total, 1), total)
		s.current.Store(&msg)
	})
	if err != nil {
		return err
	}
	building := "Building the tree"
	s.current.Store(&building)
	idx := indexFolders(tab)
	root, err := findRecord(tab, idx, src.rel)
	if err != nil {
		return err
	}
	return s.buildMFT(tab, idx, root)
}

// kid is one entry of a folder in the table: a name and its record.
type kid struct {
	name string
	rec  uint32
}

// folders indexes the entries of every folder, in record order.
type folders struct {
	start []uint32 // entries of folder r: kids[start[r]:start[r+1]]
	kids  []kid
}

func indexFolders(tab *ntfs.Table) *folders {
	n := len(tab.Files)
	count := make([]uint32, n+1)
	each := func(fn func(parent uint32, k kid)) {
		for rec := range tab.Files {
			if !tab.Files[rec].InUse() {
				continue
			}
			tab.Names(uint32(rec), func(nr ntfs.NameRef) {
				if nr.Parent != uint32(rec) { // the root is its own parent
					fn(nr.Parent, kid{nr.Name, uint32(rec)})
				}
			})
		}
	}
	each(func(p uint32, _ kid) { count[p+1]++ })
	for i := 1; i <= n; i++ {
		count[i] += count[i-1]
	}
	f := &folders{start: count, kids: make([]kid, count[n])}
	next := append([]uint32(nil), count[:n]...)
	each(func(p uint32, k kid) {
		f.kids[next[p]] = k
		next[p]++
	})
	return f
}

func (f *folders) of(rec uint32) []kid {
	if int(rec)+1 >= len(f.start) {
		return nil
	}
	return f.kids[f.start[rec]:f.start[rec+1]]
}

// findRecord returns the record of the folder rel (path components below
// the volume root), matching names case-insensitively like Windows. A
// link or an ambiguous name (a case-sensitive folder) is an error, so
// that the lister handles such paths.
func findRecord(tab *ntfs.Table, idx *folders, rel []string) (uint32, error) {
	rec := uint32(ntfs.RootRecord)
	if int(rec) >= len(tab.Files) || !tab.Files[rec].InUse() || !tab.Files[rec].IsDir() {
		// A damaged MFT: buildMFT and of would index past the table.
		return 0, fmt.Errorf("the MFT has no root folder (%d records)", len(tab.Files))
	}
	if len(rel) == 0 {
		return rec, nil
	}
	for _, name := range rel {
		found, n := uint32(0), 0
		for _, k := range idx.of(rec) {
			if strings.EqualFold(k.name, name) {
				found = k.rec
				n++
			}
		}
		if n != 1 {
			return 0, fmt.Errorf("%q: %d matches in the MFT", name, n)
		}
		f := &tab.Files[found]
		if !f.IsDir() || f.IsLink() {
			return 0, fmt.Errorf("%q is not a plain folder in the MFT", name)
		}
		rec = found
	}
	return rec, nil
}

// mftItem is a folder to expand while building.
type mftItem struct {
	node    *Node
	rec     uint32
	path    string
	covered bool // inside a cleanup match
	meta    bool // an NTFS metafile folder ($Extend)
}

// kidList lets the cleanup matcher read a folder being built.
type kidList struct {
	kids []*Node
	ents []mftEntry
}

type mftEntry struct {
	size int64
	dir  bool
}

func (l *kidList) Len() int          { return len(l.kids) }
func (l *kidList) Name(i int) string { return l.kids[i].Name }
func (l *kidList) IsDir(i int) bool  { return l.ents[i].dir }
func (l *kidList) Size(i int) int64  { return l.ents[i].size }

// mftBuilder holds the state of buildMFT.
type mftBuilder struct {
	s       *Scan
	tab     *ntfs.Table
	idx     *folders
	counted []uint64 // a bit per record: hard links already counted
	// queued has a bit per folder record already queued: in a damaged MFT
	// a folder can have names in two folders, or be inside itself, and
	// would be read twice or forever.
	queued []uint64
	stack  []mftItem
	order  []*Node // folders in the order expanded, the root first
	links  []linkTarget
	list   kidList
	// The root is visible to queries: its children and totals are kept
	// aside until the whole tree is published.
	rootKids   []*Node
	rootTotals [4]int64
}

// buildMFT builds the subtree of record root below the scan root and
// publishes it.
func (s *Scan) buildMFT(tab *ntfs.Table, idx *folders, root uint32) error {
	words := (len(tab.Files) + 63) / 64
	b := &mftBuilder{s: s, tab: tab, idx: idx, counted: make([]uint64, words), queued: make([]uint64, words)}
	tr := s.Tree
	b.queue(root)
	b.stack = []mftItem{{node: tr.Root, rec: root, path: tr.RootPath}}
	for len(b.stack) > 0 {
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		it := b.stack[len(b.stack)-1]
		b.stack = b.stack[:len(b.stack)-1]
		b.expand(it)
	}

	// Totals bottom-up: in reverse expansion order every folder comes
	// after all folders below it.
	for _, d := range slices.Backward(b.order[1:]) {
		t := [4]int64{d.size.Load(), d.alloc.Load(), d.files.Load(), d.dirs.Load()}
		if p := d.Parent; p == tr.Root {
			for i := range t {
				b.rootTotals[i] += t[i]
			}
		} else {
			p.size.Add(t[0])
			p.alloc.Add(t[1])
			p.files.Add(t[2])
			p.dirs.Add(t[3])
		}
	}
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	s.vol.markCounted(b.counted)
	s.publishMFT(b.order, b.rootKids, b.rootTotals, b.links)
	return nil
}

// expand creates the entries of one folder and queues its subfolders.
func (b *mftBuilder) expand(it mftItem) {
	dir := it.node
	b.order = append(b.order, dir)
	entries := b.idx.of(it.rec)
	b.list.kids, b.list.ents = b.list.kids[:0], b.list.ents[:0]
	for _, e := range entries {
		f := &b.tab.Files[e.rec]
		n := newNode(e.name, dir, ntfs.UnixSeconds(f.MTime))
		if f.Attrs&(ntfs.AttrHidden|ntfs.AttrSystem) != 0 {
			n.setFlag(flagHidden)
		}
		b.list.kids = append(b.list.kids, n)
		b.list.ents = append(b.list.ents, mftEntry{size: f.Size, dir: f.IsDir() && !f.IsLink()})
	}
	// Like Scan.scanDir, the rules see every entry, excluded ones too.
	tags, covered := b.s.matchMFT(it, &b.list)

	ex := b.s.opts.Exclude
	var exHere map[string]bool
	if ex != nil {
		exHere = ex.inDir(it.path)
	}
	kids := make([]*Node, 0, len(entries))
	var t [4]int64 // size, alloc, files, dirs
	for i, e := range entries {
		f := &b.tab.Files[e.rec]
		n := b.list.kids[i]
		if ex != nil && ex.match(exHere, n.Name) {
			if !f.IsDir() || f.IsLink() {
				continue // excluded files and links are left out
			}
			n.setFlag(flagDir | flagExcluded)
			kids = append(kids, n)
			continue
		}
		if tags != nil && !f.IsLink() {
			n.setTag(tags[i])
		}
		b.entry(it, covered, n, e.rec, &t)
		kids = append(kids, n)
	}
	if dir == b.s.Tree.Root {
		b.rootKids, b.rootTotals = kids, t
		return
	}
	dir.children = kids // not reachable from the root yet
	dir.size.Store(t[0])
	dir.alloc.Store(t[1])
	dir.files.Store(t[2])
	dir.dirs.Store(t[3])
	dir.setFlag(flagListed)
}

// entry sets up the node n for record rec in the folder it, adding to the
// folder's totals t, like Scan.addEntry.
func (b *mftBuilder) entry(it mftItem, covered bool, n *Node, rec uint32, t *[4]int64) {
	f := &b.tab.Files[rec]
	meta := it.meta || rec < ntfs.FirstUserRecord
	if meta {
		n.setFlag(flagMeta)
	}
	switch {
	case f.IsLink():
		n.setFlag(flagLink)
		if target := b.tab.Target(rec); target != "" {
			b.links = append(b.links, linkTarget{n, target})
		}
	case f.IsDir() && cloudFolder(f):
		n.setFlag(flagDir | flagCloud)
		t[3]++
	case f.IsDir() && !b.queue(rec):
		// Already read under another name: damaged. Shown as a folder
		// that could not be read, not read again.
		n.setFlag(flagDir | flagErr | flagListed)
		b.s.errs.Add(1)
		t[3]++
	case f.IsDir():
		n.setFlag(flagDir)
		t[3]++
		b.stack = append(b.stack, mftItem{
			node: n, rec: rec, path: filepath.Join(it.path, n.Name),
			covered: covered || n.tag() != 0, meta: meta,
		})
	default:
		size, alloc, cloud := fileSizes(f, b.tab.Wof(rec), meta)
		if cloud {
			n.setFlag(flagCloud)
		}
		word, bit := rec/64, uint64(1)<<(rec%64)
		if alloc == 0 && size > 0 && !cloud {
			n.setFlag(flagNoData)
		}
		switch {
		case b.counted[word]&bit != 0:
			alloc = 0 // a hard link to data already counted
			n.setFlag(flagLinked)
			b.s.hard.see(mftLinkKey(rec, f), n, nil)
		case b.names(rec) > 1:
			b.s.hard.see(mftLinkKey(rec, f), n, nil)
		}
		b.counted[word] |= bit
		n.size.Store(size)
		n.alloc.Store(alloc)
		t[0] += size
		t[1] += alloc
		t[2]++
	}
}

// names returns how many names (hard links) the file in record rec has.
func (b *mftBuilder) names(rec uint32) int {
	n := 0
	b.tab.Names(rec, func(ntfs.NameRef) { n++ })
	return n
}

// mftLinkKey is the hardLinks key of the file f in record rec: its file
// ID, as a folder listing has it.
func mftLinkKey(rec uint32, f *ntfs.File) linkKey {
	return linkKey{0, uint64(rec) | uint64(f.Seq)<<48}
}

// queue marks the folder record rec queued and reports whether it was not
// yet.
func (b *mftBuilder) queue(rec uint32) bool {
	word, bit := rec/64, uint64(1)<<(rec%64)
	if b.queued[word]&bit != 0 {
		return false
	}
	b.queued[word] |= bit
	return true
}

// matchMFT runs the cleanup rules on a folder, like Scan.match.
func (s *Scan) matchMFT(it mftItem, l *kidList) (tags []patterns.Tag, covered bool) {
	dir := it.node
	if it.covered || dir.tag() != 0 {
		return nil, true
	}
	self, tags := s.Tree.rules.Match(it.path, l)
	if self != 0 {
		dir.setTag(self)
		return nil, true
	}
	return tags, false
}

// publishMFT assigns IDs in expansion order (each folder's entries
// together, like the lister) and makes the tree visible at once.
func (s *Scan) publishMFT(order, rootKids []*Node, totals [4]int64, links []linkTarget) {
	t := s.Tree
	root := t.Root
	n := len(rootKids)
	for _, d := range order {
		if d != root {
			n += len(d.children)
		}
	}
	t.lockW()
	t.nodes = slices.Grow(t.nodes, n) // millions of nodes: grow once, not by doubling
	for _, d := range order {
		kids := d.children
		if d == root {
			kids = rootKids
		}
		base := uint32(len(t.nodes))
		for i, k := range kids {
			k.ID = base + uint32(i)
		}
		t.nodes = append(t.nodes, kids...)
	}
	if len(links) > 0 && t.linkTargets == nil {
		t.linkTargets = map[uint32]string{}
	}
	for _, l := range links {
		t.linkTargets[l.node.ID] = l.target
	}
	root.children = rootKids
	root.size.Add(totals[0])
	root.alloc.Add(totals[1])
	root.files.Add(totals[2])
	root.dirs.Add(totals[3])
	root.setFlag(flagListed)
	t.unlockW()

	s.bytes.Store(totals[0])
	s.alloc.Store(totals[1])
	s.files.Store(totals[2])
	s.dirs.Store(totals[3])
}

// cloudFolder reports whether a folder is a cloud placeholder whose
// listing is not on this disk (an online-only OneDrive folder): a cloud
// files reparse point (IO_REPARSE_TAG_CLOUD, CLOUD_1 … CLOUD_F) marked
// RECALL_ON_OPEN. The attribute alone is not enough: on disk the bit
// 0x40000 is also set on ordinary folders (user profiles, Program Files,
// build folders; the API does not report it for them), and taking those
// for cloud folders left most of a drive out.
func cloudFolder(f *ntfs.File) bool {
	return f.Attrs&ntfs.AttrRecallOnOpen != 0 && f.Tag&0xFFFF0FFF == 0x9000001A
}

// wofTag is the reparse tag of files compressed by the Windows Overlay
// Filter (CompactOS, compact /exe): their data is in the named stream
// WofCompressedData, the unnamed one is empty and sparse.
const wofTag = 0x80000017

// fileSizes returns the size and allocation of a file as the Windows
// lister reports them (see makeEntry and compressedSize), and whether it
// is a cloud placeholder. wof is the size of its WofCompressedData stream.
// meta adds named streams for NTFS metafiles.
//
// The attribute header's allocated size counts the holes of a sparse
// stream; Total is what is really allocated. A cloud placeholder whose
// data is not on this disk (OneDrive's are sparse) takes only that, which
// is also what the listing reports for it.
func fileSizes(f *ntfs.File, wof int64, meta bool) (size, alloc int64, cloud bool) {
	size, alloc = f.Size, f.Alloc
	cloud = f.Attrs&(ntfs.AttrRecallOnDataAccess|ntfs.AttrOffline) != 0
	switch {
	case f.Attrs&(ntfs.AttrSparse|ntfs.AttrCompressed) != 0 || f.Sparse():
		alloc = f.Total
		if f.Tag == wofTag && !cloud {
			alloc = wof
		}
	case !cloud && alloc == 0 && size > 0:
		alloc = f.Total
		if f.Tag == wofTag {
			alloc = wof
		}
	}
	if meta && f.Tag != wofTag {
		size += f.Streams
		alloc += f.Streams
	}
	return size, alloc, cloud
}
