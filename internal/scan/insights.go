package scan

import (
	"bytes"
	"cmp"
	"fmt"
	"hash/maphash"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"moraina/internal/drive"
	"moraina/internal/patterns"
)

// Insights are cleanup hints that fixed rules cannot express: an archive
// beside the folder it was extracted to, folder trees that look duplicated,
// numbered sequences of files, version folders side by side, large logs,
// folders of millions of tiny files, dependency folders of projects nobody
// touched in years, virtual disks that need compacting, and what NTFS
// compression saves. They are worked out from the finished tree (names,
// sizes and times; no file is read) in one walk that yields the read lock
// like the other queries and stops after a time budget.

// The kinds of insight, one group each.
const (
	InsightArchives    = "archive-extracted"
	InsightDuplicates  = "duplicate-trees"
	InsightSequences   = "sequences"
	InsightVersions    = "version-folders"
	InsightLogs        = "large-logs"
	InsightTinyFiles   = "tiny-files"
	InsightStale       = "stale-projects"
	InsightVMDisks     = "vm-disk-compaction"
	InsightCompression = "compression"
)

// Item roles in an insight.
const (
	RoleRedundant = "redundant" // what the insight suggests removing
	RoleKeep      = "keep"      // what to keep (the extracted folder, the newest version)
	RoleCopy      = "copy"      // one of several equal copies
	RoleMember    = "member"    // part of a sequence
	RoleInfo      = "info"      // context (the project of a dependency folder)
)

// InsightItem is a file or folder an insight is about.
type InsightItem struct {
	ID    uint32 `json:"id"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
	Alloc int64  `json:"alloc"`
	// Newest is the latest modification time in the item (its own for a
	// file), unix seconds; 0 if not known.
	Newest int64  `json:"newest"`
	Role   string `json:"role"`
	// Growth is how much the item grew since the scan it is compared
	// with, if a comparison is on (large logs only).
	Growth *int64 `json:"growth,omitempty"`
}

// Command is a step of a manual procedure, with a command to copy.
type Command struct {
	Label   string `json:"label"`
	Command string `json:"command,omitempty"`
}

// Insight is one finding.
type Insight struct {
	Title string `json:"title"`
	// Note explains the finding in a sentence.
	Note string `json:"note"`
	// Size and Alloc estimate what acting on the finding frees (0 if it
	// cannot be told, as for a virtual disk before compacting).
	Size  int64 `json:"size"`
	Alloc int64 `json:"alloc"`
	// Total is the size of everything the finding covers, in the mode.
	Total int64 `json:"total"`
	// Count is how many files or folders the finding stands for.
	Count  int   `json:"count"`
	Newest int64 `json:"newest"`
	// Items lists the files and folders involved, at most maxInsightItems.
	Items    []InsightItem `json:"items"`
	Commands []Command     `json:"commands,omitempty"`
}

// InsightGroup collects the findings of one kind.
type InsightGroup struct {
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Safety      patterns.Safety `json:"safety"`
	// Info marks groups that report rather than suggest removing anything;
	// their sizes are not space to free.
	Info  bool  `json:"info,omitempty"`
	Size  int64 `json:"size"`
	Alloc int64 `json:"alloc"`
	// Count is the number of findings, Items may list fewer.
	Count    int       `json:"count"`
	Findings []Insight `json:"findings"`
}

// InsightResult is what Insights found.
type InsightResult struct {
	Groups []InsightGroup `json:"groups"`
	// Partial is set when the time budget ran out before the walk was
	// over: findings in the folders not reached are missing.
	Partial   bool  `json:"partial"`
	ElapsedMs int64 `json:"elapsedMs"`
	// Nodes is how many files and folders were looked at.
	Nodes int64 `json:"nodes"`
}

// InsightOptions tune Insights.
type InsightOptions struct {
	// Skip holds IDs the user chose not to see (Settings > Cleanup's
	// ignored list): findings about them are left out, and nothing below
	// a skipped folder is looked at.
	Skip map[uint32]bool
	// StaleAfter is how long a project must be untouched to count as
	// stale; 0 means StaleAfter.
	StaleAfter time.Duration
	// Budget bounds the walk; 0 means defaultInsightBudget.
	Budget time.Duration
	// Windows adds the Windows-only hints (compaction steps, compact.exe).
	Windows bool
}

const (
	defaultInsightBudget = 15 * time.Second
	maxInsightItems      = 20
	maxInsightFindings   = 200

	mb = 1 << 20
	gb = 1 << 30

	archiveMinSize     = 1 * mb
	duplicateMinSize   = 20 * mb
	sequenceMinCount   = 10
	sequenceMinSize    = 50 * mb
	logSequenceMinSize = 10 * mb
	versionMinSize     = 50 * mb
	versionSimilar     = 0.4 // a version is at least this share of the largest
	versionNameOverlap = 0.4 // numbered versions share this share of child names
	logMinSize         = 50 * mb
	tinyMinFiles       = 10_000
	tinyMinWaste       = 100 * mb
	tinyMaxAvg         = 16 << 10 // files average at most this, or
	tinyMinWasteShare  = 4        // cluster waste is at least 1/4 of their size
	compressedMinSaved = 256 * mb
	compressibleMin    = 1 * gb
	compressFileMin    = 64 << 10
	recentlyWritten    = 7 * 24 * time.Hour
)

// Insights works out the insights for the subtree of id. now decides what
// is stale and recent. It returns nil if id is unknown.
func (t *Tree) Insights(id uint32, m Mode, now time.Time, opts InsightOptions) *InsightResult {
	start := time.Now()
	budget := opts.Budget
	if budget <= 0 {
		budget = defaultInsightBudget
	}
	w := &insightWalk{
		t:          t,
		m:          m,
		now:        now,
		opts:       opts,
		hide:       t.hideHidden.Load(),
		seed:       maphash.MakeSeed(),
		deadline:   start.Add(budget),
		rebuild:    map[patterns.Tag]bool{},
		vmDisk:     map[patterns.Tag]string{},
		dups:       map[uint64][]*Node{},
		dupSig:     map[*Node]uint64{},
		wantNewest: map[*Node]bool{},
		newestOf:   map[*Node]int64{},
		names:      map[*Node]map[string]bool{},
		soft:       map[*Node]bool{},
		seq:        seqState{idx: map[uint64]int{}},
	}
	for _, r := range t.rules.Rules() {
		switch {
		case r.Safety == patterns.Rebuildable && (r.Category == "dependencies" || r.Category == "build-output"):
			w.rebuild[r.Tag] = true
		case r.ID == "wsl-disk":
			w.vmDisk[r.Tag] = "wsl"
		case r.ID == "docker-disk":
			w.vmDisk[r.Tag] = "docker"
		}
	}
	w.r = t.rlock()
	root := t.lookup(id)
	if root == nil {
		w.r.unlock()
		return nil
	}
	w.compress = opts.Windows && canCompress(t.path(root))
	if root.IsDir() && !root.has(flagLink|flagMount|flagExcluded|flagCloud) && root.tag() == 0 {
		w.walk(root)
	}
	w.finishDuplicates()
	w.r.unlock()

	res := &InsightResult{Groups: w.groups(), Partial: w.partial, Nodes: w.nodes}
	res.ElapsedMs = time.Since(start).Milliseconds()
	return res
}

// insightWalk is the state of one Insights walk. The maps hold only
// candidates (folders above a size, members of a version group), not every
// folder, so memory stays small on huge trees.
type insightWalk struct {
	t        *Tree
	r        *reader
	m        Mode
	now      time.Time
	opts     InsightOptions
	hide     bool
	seed     maphash.Seed
	deadline time.Time
	partial  bool
	nodes    int64

	rebuild map[patterns.Tag]bool   // rebuildable project rules (node_modules, target, ...)
	vmDisk  map[patterns.Tag]string // WSL and Docker disk rules
	// compress: NTFS compression works where the scan is (compact advice).
	compress bool

	dups       map[uint64][]*Node // folder signature -> folders above duplicateMinSize
	dupSig     map[*Node]uint64
	wantNewest map[*Node]bool // version candidates whose newest time is needed
	newestOf   map[*Node]int64
	names      map[*Node]map[string]bool // child names of numbered version candidates
	soft       map[*Node]bool            // whether a candidate lies in installed software

	seq seqState // reused by sequences

	found map[string][]Insight
}

// frame is a folder being walked: its children are visited one by one,
// then it is finished and adds to its parent.
type frame struct {
	n *Node
	i int
	// The signature of the folder: a commutative mix of its children's.
	sum, xor uint64
	// newest is the latest modification time in the folder, leaving out
	// rebuildable folders (node_modules, target, ...).
	newest int64
	// Files, size and cluster waste of tiny-file hotspots reported below.
	repFiles, repSize, repWaste int64
	// Bytes NTFS compression saves (and saves in reported folders below),
	// and bytes that would compress well but are not compressed.
	saved, repSaved   int64
	packable, repPack int64
	// noCompress is set if the folder holds files NTFS compression must
	// not be suggested for (virtual disks, databases).
	noCompress bool
	// matches are the rebuildable folders directly in this folder.
	matches []*Node
	// versions are groups of version folders to judge once their newest
	// times are known.
	versions []versionGroup
	quiet    bool // inside a hidden folder the tree hides: count, but report nothing
}

type versionGroup struct {
	members []*Node
	strong  bool
}

func (w *insightWalk) add(kind string, in Insight) {
	if w.found == nil {
		w.found = map[string][]Insight{}
	}
	w.found[kind] = append(w.found[kind], in)
}

// expired counts n visited nodes and reports whether the budget ran out.
func (w *insightWalk) expired(n int) bool {
	w.nodes += int64(n)
	w.r.visited(n)
	if w.nodes&0xfff < int64(n) && time.Now().After(w.deadline) {
		w.partial = true
	}
	return w.partial
}

func (w *insightWalk) mix(x uint64) uint64 {
	// splitmix64's finalizer.
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// childSig is what a child adds to its folder's signature: its name, size
// and kind, and for a folder its own signature.
func (w *insightWalk) childSig(c *Node, sub uint64) uint64 {
	h := maphash.String(w.seed, c.Name)
	return w.mix(h ^ w.mix(uint64(c.Size())) ^ w.mix(sub+uint64(c.flags.Load()&flagDir)))
}

func (f *frame) addSig(s uint64) {
	f.sum += s
	f.xor ^= s<<7 | s>>57
}

// walk visits the subtree of root depth first. Rule matches (caches,
// node_modules, ...), links, mount points, excluded and skipped folders are
// not descended into: they count with their totals.
func (w *insightWalk) walk(root *Node) {
	stack := []frame{w.enter(root, false)}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i < len(f.n.children) {
			c := f.n.children[f.i]
			f.i++
			if w.expired(1) {
				return
			}
			if c.IsDir() && !c.has(flagLink|flagMount|flagExcluded|flagCloud) && c.tag() == 0 && !w.opts.Skip[c.ID] {
				quiet := f.quiet || (w.hide && c.has(flagHidden))
				stack = append(stack, w.enter(c, quiet))
				continue
			}
			w.leaf(f, c)
			continue
		}
		done := *f
		stack = stack[:len(stack)-1]
		sig := w.finish(&done)
		if len(stack) > 0 {
			p := &stack[len(stack)-1]
			p.addSig(w.childSig(done.n, sig))
			p.newest = max(p.newest, done.newest)
			p.repFiles += done.repFiles
			p.repSize += done.repSize
			p.repWaste += done.repWaste
			p.noCompress = p.noCompress || done.noCompress
			p.saved += done.saved
			p.repSaved += done.repSaved
			p.packable += done.packable
			p.repPack += done.repPack
		}
	}
}

// leaf adds a child that is not descended into to its folder f.
func (w *insightWalk) leaf(f *frame, c *Node) {
	var sub uint64
	if c.IsDir() {
		sub = uint64(c.files.Load())<<1 | 1
	}
	f.addSig(w.childSig(c, sub))
	tag := c.tag()
	if !w.rebuild[tag] {
		f.newest = max(f.newest, c.MTime())
	}
	quiet := f.quiet || (w.hide && c.has(flagHidden)) || w.opts.Skip[c.ID]
	if quiet {
		return
	}
	switch {
	case w.rebuild[tag]:
		f.matches = append(f.matches, c)
	case w.vmDisk[tag] != "" && !c.IsDir():
		w.vmDiskInsight(c, w.vmDisk[tag])
	}
	if c.IsDir() {
		if c.tag() != 0 {
			// A rule match is not walked, but its totals tell whether it
			// is a heap of tiny files (node_modules often is).
			files, size, waste := c.files.Load(), c.Size(), c.Alloc()-c.Size()
			if tinyHotspot(files, size, waste) {
				w.tinyInsight(c, files, size, waste, 0)
				f.repFiles += files
				f.repSize += size
				f.repWaste += waste
			}
		}
		return
	}
	if c.has(flagLink | flagCloud) {
		return
	}
	size, alloc := c.Size(), c.Alloc()
	if size >= compressFileMin {
		ext := strings.ToLower(filepath.Ext(c.Name))
		f.noCompress = f.noCompress || noCompress[ext]
		switch {
		case c.has(flagLinked):
			// A further hard link: its data is counted elsewhere, not
			// compressed.
		case alloc < size-size/10:
			f.saved += size - alloc
		case compressible[ext]:
			f.packable += size
		}
	}
}

// enter starts the walk of folder d: what can be told from its listing
// alone (archives and folders, sequences, logs, version folders) is
// worked out here.
func (w *insightWalk) enter(d *Node, quiet bool) frame {
	f := frame{n: d, newest: d.MTime(), quiet: quiet}
	if quiet || w.opts.Skip[d.ID] {
		return f
	}
	kids := d.children
	w.archivesAndLogs(d, kids)
	files := 0
	for _, c := range kids {
		if !c.IsDir() {
			files++
		}
	}
	if files >= 3 {
		w.sequences(d, kids)
	}
	f.versions = w.versionCandidates(d, kids)
	// The passes above read every child (more than once): count them, so
	// that a folder of a million files does not hold off writers until
	// the walk reaches its children one by one.
	w.r.visited(3 * len(kids))
	return f
}

// extractedTo returns the folder an archive named stem was likely
// extracted to: a folder of that name, or without a browser's " (2)".
func extractedTo(stem string, dirByName func(string) *Node) *Node {
	if folder := dirByName(stem); folder != nil {
		return folder
	}
	if alt := stripCopyNumber(stem); alt != stem {
		return dirByName(alt)
	}
	return nil
}

// shown reports whether a child is one findings may name: not hidden
// while the tree hides hidden items, and not ignored.
func (w *insightWalk) shown(c *Node) bool {
	return (!w.hide || !c.has(flagHidden)) && !w.opts.Skip[c.ID]
}

// archivesAndLogs looks at the files of the folder d for archives beside
// a folder of their name, and for large logs.
func (w *insightWalk) archivesAndLogs(d *Node, kids []*Node) {
	var dirs map[string]*Node // folded name -> child folder, made when an archive is seen
	dirByName := func(name string) *Node {
		if dirs == nil {
			dirs = map[string]*Node{}
			for _, c := range kids {
				if c.IsDir() && !c.has(flagLink|flagMount) && w.shown(c) {
					dirs[strings.ToLower(c.Name)] = c
				}
			}
		}
		return dirs[strings.ToLower(name)]
	}
	logDir := logFolder(d.Name) || (d.Parent != nil && logFolder(d.Parent.Name))
	for _, c := range kids {
		if c.IsDir() || c.has(flagLink) || !w.shown(c) {
			continue
		}
		size := c.Size()
		if size < archiveMinSize {
			continue // smaller than both an archive and a log worth naming
		}
		if stem := archiveStem(c.Name); stem != "" {
			if folder := extractedTo(stem, dirByName); folder != nil {
				w.archiveInsight(c, folder)
			}
		}
		if size >= logMinSize && (logExt(c.Name) || (logDir && strings.EqualFold(filepath.Ext(c.Name), ".txt"))) {
			w.logInsight(c)
		}
	}
}

// finish completes the folder of f once all its children were visited,
// and returns its signature.
func (w *insightWalk) finish(f *frame) uint64 {
	d := f.n
	sig := w.mix(f.sum+uint64(len(d.children))) ^ f.xor
	if w.wantNewest[d] {
		w.newestOf[d] = f.newest
	}
	if f.quiet || w.opts.Skip[d.ID] {
		return sig
	}
	if d.Size() >= duplicateMinSize && d.files.Load() >= 2 && d.Parent != nil {
		w.dups[sig] = append(w.dups[sig], d)
		w.dupSig[d] = sig
	}
	for _, m := range f.matches {
		w.staleInsight(m, d, f.newest)
	}
	for _, g := range f.versions {
		w.versionInsight(g)
	}
	// Tiny files: report the folder if what it holds beyond the hotspots
	// already reported below it is a hotspot itself.
	files, size, waste := d.files.Load(), d.Size(), d.Alloc()-d.Size()
	if tinyHotspot(files-f.repFiles, size-f.repSize, waste-f.repWaste) {
		w.tinyInsight(d, files, size, waste, f.repWaste)
		f.repFiles, f.repSize, f.repWaste = files, size, waste
	}
	// Compression: report folders where it matters, not every ancestor
	// of scattered files: what is not reported below must be a large part
	// of the folder.
	if f.saved-f.repSaved >= compressedMinSaved && (f.saved-f.repSaved)*4 >= d.Size()-f.repSaved {
		w.compressionInsight(d, f.saved, false)
		f.repSaved = f.saved
	}
	if w.compress && !f.noCompress && f.packable-f.repPack >= compressibleMin && (f.packable-f.repPack)*2 >= d.Size()-f.repPack {
		w.compressionInsight(d, f.packable, true)
		f.repPack = f.packable
	}
	return sig
}

func (w *insightWalk) item(n *Node, role string) InsightItem {
	return InsightItem{ID: n.ID, IsDir: n.IsDir(), Size: n.Size(), Alloc: n.Alloc(), Newest: n.MTime(), Role: role}
}

func (w *insightWalk) sizeOf(n *Node) int64 { return n.sizeBy(w.m) }

func (w *insightWalk) archiveInsight(archive, folder *Node) {
	a, f := archive.Size(), folder.Size()
	var note string
	switch ratio := float64(f) / float64(max(a, 1)); {
	case ratio >= 0.9:
		note = fmt.Sprintf("The folder %s beside it holds %.1f× the archive's size: it looks fully extracted.", folder.Name, ratio)
	case ratio >= 0.5:
		note = fmt.Sprintf("The folder %s beside it is a bit smaller than the archive: it may lack some of its contents.", folder.Name)
	default:
		note = fmt.Sprintf("The folder %s beside it is much smaller than the archive: it may hold only part of it, or something else.", folder.Name)
	}
	w.add(InsightArchives, Insight{
		Title: archive.Name,
		Note:  note,
		Size:  a, Alloc: archive.Alloc(), Total: w.sizeOf(archive) + w.sizeOf(folder),
		Count:  1,
		Newest: archive.MTime(),
		Items:  []InsightItem{w.item(archive, RoleRedundant), w.item(folder, RoleKeep)},
	})
}

func (w *insightWalk) logInsight(c *Node) {
	note := "A large log file. Logs can usually be deleted or truncated once nothing is investigating them."
	if rotatedLog(c.Name) {
		note = "A large rotated log: the program has moved on to a newer file, so this one is only kept for looking back."
	} else if w.now.Sub(time.Unix(c.MTime(), 0)) < recentlyWritten {
		note = "A large log file that was written to in the last week: something is still logging to it, so it may keep growing. Truncate it rather than delete it while the program runs."
	}
	w.add(InsightLogs, Insight{
		Title: c.Name, Note: note,
		Size: c.Size(), Alloc: c.Alloc(), Total: w.sizeOf(c), Count: 1, Newest: c.MTime(),
		Items: []InsightItem{w.item(c, RoleRedundant)},
	})
}

type seqAgg struct {
	key         []byte // the sequence key, in a buffer reused across folders
	members     []*Node
	size, alloc int64
	newest      int64
	log         bool
}

// seqState is what sequences reuses from folder to folder, so that the
// millions of folders a walk enters cost no allocations: groups by the
// hash of their key, and the groups themselves with their buffers.
type seqState struct {
	idx  map[uint64]int
	aggs []seqAgg
}

// group returns the group of key in the folder being looked at, adding it
// if it is new.
func (st *seqState) group(seed maphash.Seed, key []byte) *seqAgg {
	h := maphash.Bytes(seed, key)
	for {
		i, ok := st.idx[h]
		if !ok {
			break
		}
		if g := &st.aggs[i]; bytes.Equal(g.key, key) {
			return g
		}
		h++ // a hash collision: probe the next slot
	}
	st.idx[h] = len(st.aggs)
	if len(st.aggs) < cap(st.aggs) {
		st.aggs = st.aggs[:len(st.aggs)+1]
	} else {
		st.aggs = append(st.aggs, seqAgg{})
	}
	g := &st.aggs[len(st.aggs)-1]
	*g = seqAgg{key: append(g.key[:0], key...), members: g.members[:0]}
	return g
}

// sequences finds numbered runs of files in one folder.
func (w *insightWalk) sequences(d *Node, kids []*Node) {
	var buf [256]byte
	st := &w.seq
	clear(st.idx)
	st.aggs = st.aggs[:0]
	for _, c := range kids {
		if c.IsDir() || c.has(flagLink) || (w.hide && c.has(flagHidden)) {
			continue
		}
		key, ok := sequenceKey(c.Name, buf[:])
		if !ok {
			continue
		}
		g := st.group(w.seed, key)
		if len(g.members) == 0 {
			g.log = logExt(c.Name) || bytes.Contains(key, []byte(".log."))
		}
		g.members = append(g.members, c)
		g.size += c.Size()
		g.alloc += c.Alloc()
		g.newest = max(g.newest, c.MTime())
	}
	for i := range st.aggs {
		g := &st.aggs[i]
		size := sizeIn(w.m, g.size, g.alloc)
		long := len(g.members) >= sequenceMinCount && size >= sequenceMinSize
		logs := g.log && len(g.members) >= 3 && size >= logSequenceMinSize
		if long || logs {
			w.sequenceInsight(d, g)
		}
		clear(g.members) // drop the references to nodes until reused
	}
}

// sequenceInsight reports the files of the sequence g in d.
func (w *insightWalk) sequenceInsight(d *Node, g *seqAgg) {
	members := make([]*Node, 0, len(g.members))
	for _, c := range g.members {
		if w.shown(c) {
			members = append(members, c)
		}
	}
	if len(members) == 0 {
		return
	}
	first, last := members[0].Name, members[0].Name
	for _, c := range members {
		if compareFold(c.Name, first) < 0 {
			first = c.Name
		}
		if compareFold(c.Name, last) > 0 {
			last = c.Name
		}
	}
	slices.SortFunc(members, func(a, b *Node) int { return cmp.Compare(w.sizeOf(b), w.sizeOf(a)) })
	items := make([]InsightItem, 0, min(len(members), maxInsightItems))
	for _, c := range members[:min(len(members), maxInsightItems)] {
		items = append(items, w.item(c, RoleMember))
	}
	note := fmt.Sprintf("%d numbered files in %s, from %s to %s.", len(members), d.Name, first, last)
	if g.log {
		note = fmt.Sprintf("%d rotated logs in %s, from %s to %s. Old rotations are rarely needed.", len(members), d.Name, first, last)
	}
	w.add(InsightSequences, Insight{
		Title: sequencePattern(members[0].Name),
		Note:  note,
		Size:  g.size, Alloc: g.alloc, Total: sizeIn(w.m, g.size, g.alloc),
		Count: len(members), Newest: g.newest,
		Items: items,
	})
}

// versionCandidates groups the child folders of d that look like versions
// or copies of one another by what they are versions of. Their newest
// times are needed to tell which one to keep, so they are only judged when
// the parent folder is finished. Inside installed software, versions side
// by side are how the software works (runtimes, plugins, backends a
// launcher picks from), so they are not looked at there.
func (w *insightWalk) versionCandidates(d *Node, kids []*Node) []versionGroup {
	var byBase map[string]*versionGroup
	var plain map[string]*Node
	for _, c := range kids {
		if !c.IsDir() || c.has(flagLink|flagMount|flagExcluded|flagCloud) || !w.shown(c) {
			continue
		}
		base, kind := versionBase(c.Name)
		switch {
		case kind == versionNone && plain == nil:
			plain = map[string]*Node{strings.ToLower(c.Name): c}
			continue
		case kind == versionNone:
			plain[strings.ToLower(c.Name)] = c
			continue
		case byBase == nil:
			byBase = map[string]*versionGroup{}
		}
		g := byBase[base]
		if g == nil {
			g = &versionGroup{}
			byBase[base] = g
		}
		g.members = append(g.members, c)
		// Only a copy marker that names what it is a copy of is strong
		// evidence: "old" and "backup" beside each other may hold anything.
		g.strong = g.strong || (kind == versionCopy && base != "")
	}
	var out []versionGroup
	for base, g := range byBase {
		if orig := plain[base]; base != "" && orig != nil {
			g.members = append(g.members, orig)
		}
		if len(g.members) >= 2 && w.total(g.members) >= versionMinSize && !w.inSoftware(d) {
			w.needNewest(g.members)
			out = append(out, *g)
		}
	}
	slices.SortFunc(out, func(a, b versionGroup) int { return cmp.Compare(a.members[0].ID, b.members[0].ID) })
	return out
}

func (w *insightWalk) total(nodes []*Node) int64 {
	var sum int64
	for _, c := range nodes {
		sum += w.sizeOf(c)
	}
	return sum
}

// needNewest asks finish to remember the newest times of nodes.
func (w *insightWalk) needNewest(nodes []*Node) {
	for _, c := range nodes {
		w.wantNewest[c] = true
		if c.tag() != 0 {
			w.newestOf[c] = c.MTime() // a rule match is not walked
		}
	}
}

// versionInsight judges a group of version folders: those of similar size
// (and, for bare version numbers, similar contents) are reported, with the
// most recently changed one to keep.
func (w *insightWalk) versionInsight(g versionGroup) {
	members := slices.Clone(g.members)
	slices.SortFunc(members, func(a, b *Node) int { return cmp.Compare(w.sizeOf(b), w.sizeOf(a)) })
	largest := w.sizeOf(members[0])
	similar := members[:0]
	for _, c := range members {
		if float64(w.sizeOf(c)) >= versionSimilar*float64(largest) && w.sizeOf(c) > 0 {
			similar = append(similar, c)
		}
	}
	if !g.strong {
		// Numbered folders and bare "old" or "backup" folders must also
		// share most of their contents' names: Photos/2021 and Photos/2022
		// are not versions of each other, nor is Backup a copy of old.
		ref := w.childNames(similar[0])
		kept := similar[:1]
		for _, c := range similar[1:] {
			if overlap(ref, w.childNames(c)) >= versionNameOverlap {
				kept = append(kept, c)
			}
		}
		similar = kept
	}
	if len(similar) < 2 {
		return
	}
	keep := similar[0]
	for _, c := range similar {
		if w.newestOf[c] > w.newestOf[keep] {
			keep = c
		}
	}
	in := Insight{Count: len(similar)}
	names := make([]string, 0, len(similar))
	for _, c := range similar {
		role := RoleRedundant
		switch {
		case c == keep:
			role = RoleKeep
		case bareCopyName(strings.ToLower(strings.TrimSpace(c.Name))):
			// A folder called just "Backup" may be someone's only backup:
			// it can be moved on its own, never with the others at once,
			// and is not counted as space to free.
			role = RoleCopy
		default:
			in.Size += c.Size()
			in.Alloc += c.Alloc()
		}
		it := w.item(c, role)
		it.Newest = w.newestOf[c]
		in.Items = append(in.Items, it)
		in.Total += w.sizeOf(c)
		in.Newest = max(in.Newest, it.Newest)
		names = append(names, c.Name)
	}
	parent := ""
	if keep.Parent != nil {
		parent = keep.Parent.Name
	}
	in.Title = strings.Join(names, ", ")
	if len(in.Title) > 120 {
		in.Title = in.Title[:117] + "…"
	}
	in.Note = fmt.Sprintf("%d folders of similar size side by side in %s. %s changed most recently; the others may be old versions or copies.",
		len(similar), parent, keep.Name)
	w.add(InsightVersions, in)
}

// childNames returns the lowercase names of the first children of n.
func (w *insightWalk) childNames(n *Node) map[string]bool {
	if s, ok := w.names[n]; ok {
		return s
	}
	s := map[string]bool{}
	for _, c := range n.children[:min(len(n.children), 500)] {
		s[strings.ToLower(c.Name)] = true
	}
	w.names[n] = s
	return s
}

// overlap is the share of the smaller set's names that are in both.
func overlap(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	if len(b) < len(a) {
		a, b = b, a
	}
	n := 0
	for k := range a {
		if b[k] {
			n++
		}
	}
	return float64(n) / float64(len(a))
}

// tinyHotspot reports whether files of the given total size and cluster
// waste are a heap of tiny files worth naming: many of them, much space
// lost, and either small on average or losing a large share of their size.
// Folders of ordinary files (an app's data, a project) waste some space
// in every last cluster, which adds up without being worth acting on.
func tinyHotspot(files, size, waste int64) bool {
	if files < tinyMinFiles || waste < tinyMinWaste {
		return false
	}
	return size/files <= tinyMaxAvg || waste*tinyMinWasteShare >= size
}

// tinyInsight reports a folder of many tiny files. below is the waste of
// the hotspots already reported inside it, which its own finding leaves
// out so that nothing counts twice.
func (w *insightWalk) tinyInsight(d *Node, files, size, waste, below int64) {
	avg := size / max(files, 1)
	note := fmt.Sprintf("%d files averaging %d bytes: each takes at least one disk cluster, so together they use far more disk space than their size. "+
		"Deleting what is not needed, or packing it into an archive, frees the difference.", files, avg)
	if below > 0 {
		note += " Folders inside it that are listed here too are not counted again."
	}
	w.add(InsightTinyFiles, Insight{
		Title: d.Name,
		Note:  note,
		// The space lost to clusters is the same whichever size is shown.
		Size: waste - below, Alloc: waste - below, Total: waste, Count: int(min(files, 1<<31-1)), Newest: d.MTime(),
		Items: []InsightItem{w.item(d, RoleInfo)},
	})
}

func (w *insightWalk) staleInsight(match, project *Node, projectNewest int64) {
	stale := w.opts.StaleAfter
	if stale <= 0 {
		stale = StaleAfter
	}
	age := w.now.Sub(time.Unix(projectNewest, 0))
	if age < stale {
		return // a project in use: its folder would only be rebuilt
	}
	note := fmt.Sprintf("%s of the project %s, which was last changed %s. Nobody seems to work on it: rebuild the folder if you come back to it.",
		match.Name, project.Name, ageText(age))
	in := Insight{
		Title: project.Name + string(filepath.Separator) + match.Name,
		Note:  note,
		Size:  match.Size(), Alloc: match.Alloc(), Total: w.sizeOf(match),
		Count: 1, Newest: projectNewest,
		Items: []InsightItem{w.item(match, RoleRedundant), w.item(project, RoleInfo)},
	}
	in.Items[1].Newest = projectNewest
	w.add(InsightStale, in)
}

// ageText says how long ago something was, coarsely.
func ageText(d time.Duration) string {
	days := int(d.Hours() / 24)
	switch {
	case days < 1:
		return "today"
	case days < 60:
		return fmt.Sprintf("%d days ago", days)
	case days < 730:
		return fmt.Sprintf("%d months ago", int(float64(days)/30.44))
	}
	return fmt.Sprintf("%d years ago", int(float64(days)/365.25))
}

func (w *insightWalk) compressionInsight(d *Node, n int64, packable bool) {
	in := Insight{
		Title: d.Name, Count: 1, Newest: d.MTime(),
		Items: []InsightItem{w.item(d, RoleInfo)},
	}
	if packable {
		in.Note = "Holds a lot of text, logs or uncompressed media that is not compressed. NTFS compression typically halves such files; it costs a little CPU when they are read."
		in.Total = n
		in.Size = n / 2 // a rough guess, shown as an estimate
		in.Alloc = in.Size
		in.Commands = []Command{{
			Label:   "Compress the folder with NTFS compression (from a command prompt). /s also marks the folder so that files added to it later are compressed too; compact /u /s undoes it",
			Command: compactCommand(w.t.path(d)),
		}}
	} else {
		in.Note = "Files here take less space on disk than their size: they are compressed (NTFS compression) or sparse. Copying them elsewhere needs their full size."
		if !w.opts.Windows {
			in.Note = "Files here take less space on disk than their size: the filesystem compresses them, or they are sparse. Copying them elsewhere needs their full size."
		}
		in.Total = n
		in.Size = n
		in.Alloc = n
	}
	w.add(InsightCompression, in)
}

// ntfsCompression tells whether NTFS compression works where a path is;
// tests replace it.
var ntfsCompression = drive.NTFSCompression

// canCompress reports whether compact /c can work where path is: on NTFS
// with clusters of at most 4 KiB, not on ReFS (Dev Drives), exFAT or
// FAT32. When that cannot be asked, the advice is given.
func canCompress(path string) bool {
	ok, known := ntfsCompression(path)
	return ok || !known
}

// compactCommand is the compact.exe command line that compresses the
// folder at path. A quoted path must not end in a backslash, which would
// escape the closing quote, so a drive root (C:\) goes unquoted.
func compactCommand(path string) string {
	if strings.HasSuffix(path, `\`) || strings.HasSuffix(path, "/") {
		return `compact /c /s:` + path + ` /i /q`
	}
	return `compact /c /s:"` + path + `" /i /q`
}

// vmDiskInsight explains how to compact a WSL or Docker virtual disk,
// which never shrinks by itself.
func (w *insightWalk) vmDiskInsight(c *Node, kind string) {
	if !w.opts.Windows || !strings.EqualFold(filepath.Ext(c.Name), ".vhdx") {
		return
	}
	path := w.t.path(c)
	psPath := "'" + strings.ReplaceAll(path, "'", "''") + "'"
	steps := []Command{}
	app := appManagedDisk(path)
	switch {
	case kind == "docker" || app == "Docker Desktop":
		kind = "docker"
		steps = append(steps,
			Command{Label: "Free space inside Docker first (removes stopped containers, unused networks, dangling images and build cache)", Command: "docker system prune"},
			Command{Label: "Quit Docker Desktop (its tray icon > Quit)"},
		)
	case app != "":
		// The app runs its own distribution: nobody logs into it to trim.
		steps = append(steps, Command{Label: "Free space in " + app + " first (remove images and containers you no longer need there), then quit it"})
	default:
		steps = append(steps, Command{Label: "Free space inside the distribution first, then let it hand the free blocks back (run inside WSL)", Command: "sudo fstrim -av"})
	}
	steps = append(steps,
		Command{Label: "Stop WSL so that nothing uses the disk", Command: "wsl --shutdown"},
		Command{Label: "Compact it from an administrator PowerShell (needs the Hyper-V module)", Command: "Optimize-VHD -Path " + psPath + " -Mode Full"},
		Command{Label: "…or, without Hyper-V, with diskpart from an administrator prompt: run diskpart, then these lines", Command: `select vdisk file="` + path + `"` + "\nattach vdisk readonly\ncompact vdisk\ndetach vdisk\nexit"},
	)
	name := "WSL disk"
	switch {
	case kind == "docker":
		name = "Docker disk"
	case app != "":
		name = app + " disk"
	}
	w.add(InsightVMDisks, Insight{
		Title:    name + ": " + c.Name,
		Note:     "A virtual disk only grows: space freed inside it stays allocated here until the disk is compacted. Moraina never runs these steps; run them yourself when nothing uses the disk.",
		Total:    w.sizeOf(c),
		Count:    1,
		Newest:   c.MTime(),
		Items:    []InsightItem{w.item(c, RoleInfo)},
		Commands: steps,
	})
}

// finishDuplicates reports the groups of folders with equal signatures.
// Copies inside installed software are left out: a program that ships the
// same runtime or plugin twice needs both, and "keep one" would break it.
// Groups are taken largest first, and the copies inside a copy already
// reported (the subfolders of equal folders are equal too) are not
// reported again, so that no space counts twice.
func (w *insightWalk) finishDuplicates() {
	type dupGroup struct {
		members []*Node
		size    int64
	}
	var groups []dupGroup
	for _, nodes := range w.dups {
		if members := w.dupMembers(nodes); len(members) >= 2 {
			groups = append(groups, dupGroup{members: members, size: w.sizeOf(members[0])})
		}
	}
	slices.SortFunc(groups, func(a, b dupGroup) int {
		return cmp.Or(cmp.Compare(b.size, a.size), cmp.Compare(a.members[0].ID, b.members[0].ID))
	})
	reported := map[*Node]bool{}
	within := func(n *Node) bool {
		for p := n.Parent; p != nil; p = p.Parent {
			if reported[p] {
				return true
			}
		}
		return false
	}
	for _, g := range groups {
		var free []*Node
		var ref *Node // a copy inside a reported copy, to show what the others copy
		for _, n := range g.members {
			switch {
			case !within(n):
				free = append(free, n)
			case ref == nil:
				ref = n
			}
		}
		if len(free) == 0 || (len(free) == 1 && ref == nil) {
			continue
		}
		for _, n := range free {
			reported[n] = true
		}
		w.duplicateInsight(free, ref)
	}
}

// dupMembers returns the folders of nodes (of equal signatures) that may be
// copies of one another, by ID: not inside another of them, which cannot
// be its copy, and not inside installed software.
func (w *insightWalk) dupMembers(nodes []*Node) []*Node {
	if len(nodes) < 2 {
		return nil
	}
	members := nodes[:0:0]
	for _, n := range nodes {
		inside := false
		for _, o := range nodes {
			if o != n && isAncestor(o, n) {
				inside = true
				break
			}
		}
		if !inside && !w.inSoftware(n) {
			members = append(members, n)
		}
	}
	slices.SortFunc(members, func(a, b *Node) int { return cmp.Compare(a.ID, b.ID) })
	return members
}

// duplicateInsight reports equal folders, copies; ref, if set, is one
// more copy inside a folder that is reported as a copy itself.
func (w *insightWalk) duplicateInsight(copies []*Node, ref *Node) {
	all := len(copies)
	if ref != nil {
		all++
	}
	extra := int64(all - 1) // the copies beyond one
	size := copies[0].Size()
	// What deleting all copies but one frees on disk: everything but the
	// largest. Copies that are hard links of one another allocate (next
	// to) nothing, as their data is counted once, so they free nothing.
	var allocs, largest int64
	for _, n := range append(slices.Clip(copies), ref) {
		if n != nil {
			allocs += n.Alloc()
			largest = max(largest, n.Alloc())
		}
	}
	alloc := allocs - largest
	note := fmt.Sprintf("%d folders with the same names and sizes inside. Keep one; the files were not compared byte by byte.", all)
	if ref != nil {
		note = fmt.Sprintf("%d folders with the same names and sizes inside; one of them lies in a larger duplicated folder listed separately. The files were not compared byte by byte.", all)
	}
	if alloc < largest*extra/2 {
		note += " Most of their data is stored once on disk (hard links of one another, or compressed in all but one), so deleting copies frees little space."
	}
	in := Insight{
		Title: copies[0].Name,
		Note:  note,
		Size:  size * extra, Alloc: alloc,
		Total: w.sizeOf(copies[0]) * int64(all),
		Count: all,
	}
	for _, n := range copies[:min(len(copies), maxInsightItems)] {
		in.Items = append(in.Items, w.item(n, RoleCopy))
		in.Newest = max(in.Newest, n.MTime())
	}
	if ref != nil {
		in.Items = append(in.Items, w.item(ref, RoleInfo))
	}
	w.add(InsightDuplicates, in)
}

// inSoftware reports whether the folder d lies inside installed software,
// package stores or IDE plugins (see patterns.Matcher.InSoftware). Only
// asked for candidates, and remembered.
func (w *insightWalk) inSoftware(d *Node) bool {
	soft, ok := w.soft[d]
	if !ok {
		soft = w.t.rules.InSoftware(w.t.path(d))
		w.soft[d] = soft
	}
	return soft
}

func isAncestor(a, n *Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p == a {
			return true
		}
	}
	return false
}

// insightInfo describes each kind of insight.
var insightInfo = []struct {
	kind, name, description string
	safety                  patterns.Safety
	info                    bool
}{
	{InsightStale, "Dependencies of untouched projects", "Rebuildable folders (node_modules, build output, virtual environments) of projects nobody changed for longer than Settings > Cleanup says, oldest first, not counting the folder itself. Old projects are the safest to clean: their folders are recreated when you build them again.", patterns.Rebuildable, false},
	{InsightDuplicates, "Duplicated folders", "Folders with the same structure, names and file sizes, found without reading any file. They are likely copies; the space of all but one could be freed.", patterns.Review, false},
	{InsightVersions, "Version folders side by side", "Folders that look like versions or copies of one another (v1 and v2, 1.2.3, old, backup, Copy of …) and are of similar size. The most recently changed one is marked to keep.", patterns.Review, false},
	{InsightArchives, "Archives beside their extracted folder", "Archives with a folder of the same name next to them. If the folder holds the extracted contents, the archive is a second copy; the folder's size tells how complete it is.", patterns.Review, false},
	{InsightSequences, "Numbered sequences", "Runs of numbered files (frame_0001.png …, IMG_1234.JPG …, rotated logs app.log.1 …) shown as one item each, to see where many similar files add up. Old render frames and log rotations are often not needed; photos usually are.", patterns.Review, true},
	{InsightLogs, "Large log files", "Large .log, .out and .err files, and text files in log folders. Those written to recently are still in use.", patterns.Review, false},
	{InsightTinyFiles, "Millions of tiny files", "Folders of very many small files, where the space lost to cluster rounding (on disk minus size) is large. Deleting or archiving what is not needed frees at least that much.", patterns.Review, false},
	{InsightVMDisks, "Virtual disks to compact", "WSL and Docker disks keep the space once used inside them. These steps shrink them; Moraina never runs them for you.", patterns.Review, true},
	{InsightCompression, "Compression", "Folders where NTFS compression (or sparse files) already saves space, and folders of text or uncompressed media that would compress well.", "", true},
}

// groups assembles the findings into groups, largest first within each,
// and fills in the paths.
func (w *insightWalk) groups() []InsightGroup {
	out := []InsightGroup{}
	for _, info := range insightInfo {
		found := w.found[info.kind]
		if len(found) == 0 {
			continue
		}
		if info.kind == InsightStale {
			// Oldest project first.
			slices.SortFunc(found, func(a, b Insight) int {
				return cmp.Or(cmp.Compare(a.Newest, b.Newest), cmp.Compare(b.Total, a.Total))
			})
		} else {
			slices.SortFunc(found, func(a, b Insight) int {
				return cmp.Or(cmp.Compare(sizeIn(w.m, b.Size, b.Alloc), sizeIn(w.m, a.Size, a.Alloc)), cmp.Compare(b.Total, a.Total), strings.Compare(a.Title, b.Title))
			})
		}
		g := InsightGroup{Kind: info.kind, Name: info.name, Description: info.description, Safety: info.safety, Info: info.info, Count: len(found)}
		for _, in := range found {
			g.Size += in.Size
			g.Alloc += in.Alloc
		}
		g.Findings = found[:min(len(found), maxInsightFindings)]
		for i := range g.Findings {
			for j := range g.Findings[i].Items {
				it := &g.Findings[i].Items[j]
				it.Path = w.t.Path(it.ID)
			}
		}
		out = append(out, g)
	}
	return out
}

func sizeIn(m Mode, size, alloc int64) int64 {
	if m == ModeAlloc {
		return alloc
	}
	return size
}
