// Package scan builds an in-memory tree of a directory hierarchy with
// aggregated sizes, and answers queries about it while it is being built.
package scan

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"moraina/internal/patterns"
)

const (
	flagDir     uint32 = 1 << iota
	flagErr            // the directory could not be (fully) read
	flagLink           // a symlink, junction or other reparse point, not followed
	flagMount          // a directory on another filesystem (not descended into)
	flagRemoved        // detached from the tree by Remove (moved to the trash)
	// flagCloud marks a cloud placeholder (OneDrive and the like): a file
	// whose data is not on this disk, or a directory whose listing is not,
	// which is not descended into so that scanning does not download it.
	flagCloud
	// flagHidden marks a hidden or system file or folder (Windows
	// attributes, a dot name elsewhere). It counts in its folder's totals
	// either way; queries leave it out when the tree hides hidden items.
	flagHidden
	// flagExcluded marks a folder the user excluded from scans: listed, but
	// not descended into or counted.
	flagExcluded
	// flagFollowed marks a link to a folder that Options.FollowLinks
	// descended into: a directory whose subtree is the link's target.
	flagFollowed
	// flagNoData marks a file with data but no space of its own on the
	// volume, which is not a further hard link of a file counted
	// elsewhere: its data is inline in its metadata (ext4 inline data) or
	// all holes. The disk map has nothing to ask about it.
	flagNoData
	// flagMeta marks an NTFS metafile ($MFT, $LogFile, $Extend and what is
	// in it) that an MFT scan found: a folder listing never shows them, so
	// a live refresh keeps them and lists nothing below them.
	flagMeta
	// flagLinked marks a file that is a further hard link of data counted
	// on another node, its carrier (see hardLinks): it allocates nothing
	// here, and removing it alone frees nothing.
	flagLinked
	// flagDenied marks a folder of flagErr that could not be read for lack
	// of permission (it counts in Progress.Denied).
	flagDenied
)

// tagShift is where a node's patterns.Tag lives in its flags, so that the
// tag costs no memory and is read and set atomically like the flags.
const tagShift = 16

// Node is a file or directory. For directories the counters hold the totals
// of the whole subtree; they are updated atomically while a scan runs.
type Node struct {
	Name     string
	Parent   *Node
	children []*Node // set once by the scanner, guarded by Tree.mu

	size  atomic.Int64 // logical size in bytes
	alloc atomic.Int64 // allocated size on disk in bytes
	files atomic.Int64 // number of files in the subtree
	dirs  atomic.Int64 // number of directories in the subtree

	// mtime is the modification time, unix seconds. A live refresh
	// updates it under Tree.mu while queries read it after unlocking.
	mtime atomic.Int64
	ID    uint32
	flags atomic.Uint32
}

// MTime returns the modification time of n, unix seconds.
func (n *Node) MTime() int64 { return n.mtime.Load() }

// newNode returns a node named name in parent, modified at mtime.
func newNode(name string, parent *Node, mtime int64) *Node {
	n := &Node{Name: name, Parent: parent}
	n.mtime.Store(mtime)
	return n
}

// IsDir reports whether n is a directory.
func (n *Node) IsDir() bool       { return n.flags.Load()&flagDir != 0 }
func (n *Node) has(f uint32) bool { return n.flags.Load()&f != 0 }
func (n *Node) setFlag(f uint32)  { n.flags.Or(f) }

// tag returns the cleanup rule that matched n, or 0.
func (n *Node) tag() patterns.Tag { return patterns.Tag(n.flags.Load() >> tagShift) }

// setTag records the rule that matched n. A node is tagged at most once.
func (n *Node) setTag(t patterns.Tag) { n.flags.Or(uint32(t) << tagShift) }

// Size returns the logical size of n (of its subtree for directories).
func (n *Node) Size() int64 { return n.size.Load() }

// Alloc returns the allocated size of n (of its subtree for directories).
func (n *Node) Alloc() int64 { return n.alloc.Load() }

func (n *Node) sizeBy(m Mode) int64 {
	if m == ModeAlloc {
		return n.alloc.Load()
	}
	return n.size.Load()
}

// Mode selects which size a query sorts and measures by.
type Mode int

const (
	// ModeSize measures the logical file size.
	ModeSize Mode = iota
	// ModeAlloc measures the space allocated on disk.
	ModeAlloc
)

// ParseMode maps "alloc" to ModeAlloc and anything else to ModeSize.
func ParseMode(s string) Mode {
	if s == "alloc" {
		return ModeAlloc
	}
	return ModeSize
}

// Tree owns all nodes of one scan and indexes them by ID.
type Tree struct {
	mu sync.RWMutex
	// hold keeps writers out of mu while a long read that cannot yield
	// runs (NewDiff, which needs the tree to stay as it is): they wait on
	// hold instead of queueing on mu, where a waiting writer would stall
	// every new reader (the views) until the long read is over. Writers
	// take it through lockW.
	hold     sync.RWMutex
	nodes    []*Node
	Root     *Node
	RootPath string

	// linkTargets holds where symlinks and junctions point, by node ID.
	// Links are rare, so a side map is cheaper than a field on every Node.
	linkTargets map[uint32]string // guarded by mu

	// rules tags cleanup matches (node_modules, caches, …) while scanning.
	rules *patterns.Matcher

	// hideHidden leaves hidden items out of Rows, Treemap and TopFiles.
	hideHidden atomic.Bool

	// removals counts Remove calls, so that a live refresh can tell that a
	// listing it read may already be out of date (see refresh.go).
	removals atomic.Uint64

	// tombs holds, per folder, the stand-in that the IDs of nodes removed
	// from it lead to (see forget). Guarded by mu.
	tombs map[*Node]*Node

	// longRoot is RootPath with its 8.3 short names made long (see
	// relPath), worked out once.
	longRoot struct {
		once sync.Once
		path string
	}
}

// relPath returns path relative to the root ("." for the root itself),
// ok false if it lies outside. 8.3 short names do not matter: a root given
// with them (C:\Users\RUNNER~1\...) is matched in its long form too, as
// change notifications, short names made long and other hard links' names
// come spelled long while the tree keeps the root as the user gave it; and
// a path with short names that matches neither is matched made long.
func (t *Tree) relPath(path string) (string, bool) {
	clean := filepath.Clean(path)
	if rel, ok := relIn(t.RootPath, clean); ok {
		return rel, true
	}
	t.longRoot.once.Do(func() { t.longRoot.path = longForm(t.RootPath) })
	alt := t.longRoot.path
	if alt != t.RootPath {
		if rel, ok := relIn(alt, clean); ok {
			return rel, true
		}
	}
	if strings.Contains(clean, "~") {
		if long := longForm(clean); long != clean {
			return relIn(alt, long)
		}
	}
	return "", false
}

// relIn returns path relative to root, ok false if it lies outside.
func relIn(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

type linkTarget struct {
	node   *Node
	target string
}

func newTree(rootPath string) *Tree {
	return newTreeWith(rootPath, patterns.Default())
}

func newTreeWith(rootPath string, rules *patterns.Matcher) *Tree {
	root := &Node{Name: rootPath}
	root.setFlag(flagDir)
	root.setTag(rules.MatchPath(rootPath))
	return &Tree{nodes: []*Node{root}, Root: root, RootPath: rootPath, rules: rules}
}

// Rules returns the cleanup rules the tree was tagged with: Item.Tag t
// refers to Rules()[t-1].
func (t *Tree) Rules() []patterns.Rule { return t.rules.Rules() }

// RuleIDs returns the IDs of Rules, in tag order: Item.Tag t is the rule
// RuleIDs()[t-1]. A snapshot stores them, so that its tags can be mapped
// to other rules when it is read back (Retag).
func (t *Tree) RuleIDs() []string {
	rules := t.rules.Rules()
	ids := make([]string, len(rules))
	for i, r := range rules {
		ids[i] = r.ID
	}
	return ids
}

// Retag makes the tree use the rules m: each node's tag, given by the
// rules whose IDs are saved (in tag order; nil means patterns.Default's),
// becomes the tag of the rule with the same ID in m, or none if m has no
// such rule (a disabled rule, a user rule that is gone). It is for a tree
// read back from a snapshot, before it is shown; a scan running on the
// tree would race with it.
func (t *Tree) Retag(m *patterns.Matcher, saved []string) {
	if saved == nil {
		def := patterns.Default().Rules()
		saved = make([]string, len(def))
		for i, r := range def {
			saved[i] = r.ID
		}
	}
	now := map[string]patterns.Tag{}
	for i, r := range m.Rules() {
		now[r.ID] = patterns.Tag(i + 1)
	}
	same := len(saved) == len(m.Rules())
	to := make([]patterns.Tag, len(saved)+1)
	for i, id := range saved {
		to[i+1] = now[id]
		same = same && to[i+1] == patterns.Tag(i+1)
	}
	t.lockW()
	defer t.unlockW()
	t.rules = m
	if same {
		return
	}
	const low = 1<<tagShift - 1
	for i, n := range t.nodes {
		if n.ID != uint32(i) {
			continue // a removed node's ID, leading to the node removed (forget)
		}
		f := n.flags.Load()
		var tag patterns.Tag
		if old := int(f >> tagShift); old < len(to) {
			tag = to[old]
		}
		n.flags.Store(f&low | uint32(tag)<<tagShift)
	}
}

// SetShowHidden says whether Rows, Treemap and TopFiles list hidden and
// system items. They count in their folders' totals either way.
func (t *Tree) SetShowHidden(show bool) { t.hideHidden.Store(!show) }

// ShowsHidden reports whether hidden items are listed (SetShowHidden).
func (t *Tree) ShowsHidden() bool { return !t.hideHidden.Load() }

// visible returns the filter for topChildren that leaves out hidden items
// when the tree hides them, or nil.
func (t *Tree) visible() func(ranked) bool {
	if !t.hideHidden.Load() {
		return nil
	}
	return func(x ranked) bool { return !x.n.has(flagHidden) }
}

// attach publishes the children of dir and assigns their IDs. It reports
// false, and publishes nothing, if dir was removed meanwhile (Remove while
// a live refresh scans a new folder): the subtree is gone, and its nodes
// would only take memory.
func (t *Tree) attach(dir *Node, kids []*Node) bool {
	t.lockW()
	defer t.unlockW()
	for p := dir; p != nil; p = p.Parent {
		if p.has(flagRemoved) {
			return false
		}
	}
	base := uint32(len(t.nodes))
	for i, k := range kids {
		k.ID = base + uint32(i)
	}
	t.nodes = append(t.nodes, kids...)
	dir.children = kids
	return true
}

// setLinkTargets records where links point. Their IDs must be assigned.
func (t *Tree) setLinkTargets(links []linkTarget) {
	if len(links) == 0 {
		return
	}
	t.lockW()
	if t.linkTargets == nil {
		t.linkTargets = map[uint32]string{}
	}
	for _, l := range links {
		t.linkTargets[l.node.ID] = l.target
	}
	t.unlockW()
}

// Get returns the node with the given ID, or nil.
func (t *Tree) Get(id uint32) *Node {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.lookup(id)
}

// forget lets go of the node n, which was just removed (Remove, a live
// refresh), and the nodes below it, so that their memory can be freed:
// their IDs now lead to a stand-in for removed children of n's folder (a
// tombstone, one per folder), which keeps them unknown (lookup finds it
// removed) and leads Nearest to that folder. gone, if not nil, is called
// for n and each node below it (see Scan.forgotten). Caller holds t.mu for
// writing.
func (t *Tree) forget(n *Node, gone func(*Node)) {
	tomb := t.tomb(n.Parent)
	if int(n.ID) < len(t.nodes) && t.nodes[n.ID] == n {
		t.nodes[n.ID] = tomb
	}
	t.bury(n, tomb)
	stack := slices.Clone(n.children)
	n.children = nil
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if int(c.ID) < len(t.nodes) && t.nodes[c.ID] == c {
			t.nodes[c.ID] = tomb
		}
		t.bury(c, tomb)
		if c.has(flagLink | flagFollowed) {
			delete(t.linkTargets, c.ID)
		}
		if gone != nil {
			gone(c)
		}
		stack = append(stack, c.children...)
	}
	if n.has(flagLink | flagFollowed) {
		delete(t.linkTargets, n.ID)
	}
	if gone != nil {
		gone(n)
	}
}

// tomb returns the tombstone of the folder p: a node that stands for the
// children removed from it. Caller holds t.mu for writing.
func (t *Tree) tomb(p *Node) *Node {
	if tb := t.tombs[p]; tb != nil {
		return tb
	}
	tb := &Node{Parent: p, ID: tombID}
	tb.setFlag(flagRemoved)
	if t.tombs == nil {
		t.tombs = map[*Node]*Node{}
	}
	t.tombs[p] = tb
	return tb
}

// tombID is the ID of tombstones, which is no node's: Retag and the like
// skip slots whose node has another ID than its index.
const tombID = 1<<32 - 1

// bury lets go of the tombstone of the folder d, which is being removed:
// the IDs that lead to it now lead on to tomb, the tombstone of the folder
// it was removed from (or above), so that nothing refers to d any more.
// Caller holds t.mu for writing.
func (t *Tree) bury(d, tomb *Node) {
	if tb := t.tombs[d]; tb != nil {
		tb.Parent = tomb
		delete(t.tombs, d)
	}
}

// lookup returns the node with the given ID, or nil if the ID is unknown or
// the node (or one of its ancestors) was removed. Caller holds t.mu.
func (t *Tree) lookup(id uint32) *Node {
	if int(id) >= len(t.nodes) {
		return nil
	}
	n := t.nodes[id]
	for p := n; p != nil; p = p.Parent {
		if p.has(flagRemoved) {
			return nil
		}
	}
	return n
}

// path returns the absolute path of n. Node names and parents never change,
// so no lock is needed.
func (t *Tree) path(n *Node) string {
	if n.Parent == nil {
		return t.RootPath
	}
	var parts []string
	for p := n; p.Parent != nil; p = p.Parent {
		parts = append(parts, p.Name)
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return filepath.Join(append([]string{t.RootPath}, parts...)...)
}

// Path returns the absolute path of the node with the given ID.
func (t *Tree) Path(id uint32) string {
	if n := t.Get(id); n != nil {
		return t.path(n)
	}
	return ""
}

// lockW locks the tree for writing, once no long read holds it (hold).
func (t *Tree) lockW() {
	t.hold.Lock()
	t.mu.Lock()
}

func (t *Tree) unlockW() {
	t.mu.Unlock()
	t.hold.Unlock()
}

// rlockLong read-locks the tree for a long read that needs the tree to
// stay as it is throughout, holding writers back without letting them
// queue on mu (see hold).
func (t *Tree) rlockLong() {
	t.hold.RLock()
	t.mu.RLock()
}

func (t *Tree) runlockLong() {
	t.mu.RUnlock()
	t.hold.RUnlock()
}
