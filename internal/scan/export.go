package scan

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"moraina/internal/patterns"
)

// Record flags: what a node is, as saved in a snapshot. The values are part
// of the snapshot format and must never be renumbered.
const (
	RecDir uint32 = 1 << iota
	RecErr
	RecLink
	RecMount
	RecCloud
	// RecListed marks a directory whose listing was read; a directory
	// without it was never read because the scan was cancelled first.
	RecListed
	// RecHidden marks a hidden or system file or folder (flagHidden).
	RecHidden
	// RecExcluded marks a folder excluded from the scan: listed, not read,
	// not counted (flagExcluded).
	RecExcluded
	// RecFollowed marks a link to a folder that the scan followed: a
	// directory whose subtree is the link's target (flagFollowed). It is
	// past the 8 bits that internal/snapshot stores directly, so that
	// package keeps it in a bit of its own.
	RecFollowed
	// RecLinked marks a file that is a further hard link of data counted
	// on another node (flagLinked): it allocates nothing, and removing it
	// alone frees nothing. Stored by internal/snapshot in a bit of its own
	// too (since format 1.2); ignored on a directory.
	RecLinked
)

// recFlags maps node flags to record flags.
var recFlags = [...][2]uint32{
	{flagDir, RecDir},
	{flagErr, RecErr},
	{flagLink, RecLink},
	{flagMount, RecMount},
	{flagCloud, RecCloud},
	{flagListed, RecListed},
	{flagHidden, RecHidden},
	{flagExcluded, RecExcluded},
	{flagFollowed, RecFollowed},
	{flagLinked, RecLinked},
}

// Record is one node as Export writes it and Build reads it back. Records
// come in pre-order: a directory, then its Children records (each followed
// by its own subtree), children sorted by name (NameOrder).
type Record struct {
	Name  string
	Flags uint32
	Tag   patterns.Tag
	// Size and Alloc are a file's own sizes. A directory's totals are not
	// stored: they are the sums over its subtree.
	Size, Alloc int64
	MTime       int64
	LinkTarget  string
	// Children is how many child records follow a directory.
	Children int
}

// NameOrder sorts names ignoring case first, then by their bytes: a total
// order in which names that differ only in case are adjacent, so a merge
// can match names with or without regard to case.
func NameOrder(a, b string) int {
	if c := compareFold(a, b); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func byName(a, b *Node) int { return NameOrder(a.Name, b.Name) }

// record describes n. Caller holds t.mu.
func (t *Tree) record(n *Node, rec *Record) {
	f := n.flags.Load()
	*rec = Record{Name: n.Name, Tag: patterns.Tag(f >> tagShift), MTime: n.MTime(), Children: len(n.children)}
	for _, m := range recFlags {
		if f&m[0] != 0 {
			rec.Flags |= m[1]
		}
	}
	if f&flagDir == 0 {
		rec.Size, rec.Alloc = n.size.Load(), n.alloc.Load()
	}
	if f&(flagLink|flagFollowed) != 0 {
		rec.LinkTarget = t.linkTargets[n.ID]
	}
}

// Export calls fn for every node of the tree in pre-order, children sorted
// by NameOrder, without holding more than one path of the tree in memory.
// Removed nodes are left out. fn must not keep rec. ctx stops it early.
//
// The tree is read-locked, but the lock is let go every yieldEvery nodes so
// that a writer (a live refresh, Remove) does not wait for the whole tree,
// with every reader queued behind it. Each folder's children are copied
// when the folder is written, so the records always describe a tree: a
// change made meanwhile shows in what is written after it, a folder
// already written keeps the children it had.
func (t *Tree) Export(ctx context.Context, fn func(rec *Record) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r := t.rlock()
	defer r.unlock()
	type frame struct {
		kids []*Node
		next int
	}
	var (
		rec   Record
		stack []frame
		bufs  [][]*Node // a sort buffer per depth, reused
	)
	visit := func(n *Node) error {
		t.record(n, &rec)
		if err := fn(&rec); err != nil {
			return err
		}
		if len(n.children) == 0 {
			return nil
		}
		d := len(stack)
		if d == len(bufs) {
			bufs = append(bufs, nil)
		}
		bufs[d] = append(bufs[d][:0], n.children...)
		slices.SortFunc(bufs[d], byName)
		stack = append(stack, frame{kids: bufs[d]})
		return nil
	}
	if err := visit(t.Root); err != nil {
		return err
	}
	for count := 0; len(stack) > 0; count++ {
		if count&0xfff == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		f := &stack[len(stack)-1]
		if f.next == len(f.kids) {
			stack = stack[:len(stack)-1]
			continue
		}
		n := f.kids[f.next]
		f.next++
		if err := visit(n); err != nil {
			return err
		}
		r.visited(1)
	}
	return nil
}

// ErrCorrupt is returned by Build and NewDiff for records that do not
// describe a tree.
var ErrCorrupt = errors.New("corrupt snapshot")

// MaxDepth caps how deeply the folders of a tree read back (Build) or
// compared with (NewDiff) may nest. A real file system stays far below it
// (a Windows path of at most 32,767 characters has fewer than 16,384
// levels), and it keeps the walks over a tree, many of them recursive,
// from exhausting the stack on a crafted snapshot.
const MaxDepth = 1 << 16

// errTooDeep refuses records nested deeper than MaxDepth.
var errTooDeep = fmt.Errorf("%w: folders nested more than %d levels deep", ErrCorrupt, MaxDepth)

// maxNodes caps the nodes of a tree read back: IDs above it are reserved
// for the nodes a Diff shows as removed.
const maxNodes = 1 << 30

// sums is what a node adds to its parent's totals, the way the scanner
// counts (see Node.counts).
type sums struct{ size, alloc, files, dirs int64 }

func (s *sums) add(o sums) {
	s.size += o.size
	s.alloc += o.alloc
	s.files += o.files
	s.dirs += o.dirs
}

// contribution is what a node with flags f and subtree totals own adds to
// its parent.
func contribution(f uint32, own sums) sums {
	switch {
	case f&(RecLink|RecMount|RecExcluded) != 0:
		// An excluded folder counts nothing, as when it was scanned.
		return sums{size: own.size, alloc: own.alloc}
	case f&RecDir != 0:
		return sums{own.size, own.alloc, own.files, own.dirs + 1}
	default:
		return sums{own.size, own.alloc, 1, 0}
	}
}

// nodeSlab hands out nodes from large blocks: millions of small allocations
// would make loading a snapshot several times slower.
type nodeSlab struct{ free []Node }

func (s *nodeSlab) alloc() *Node {
	if len(s.free) == 0 {
		s.free = make([]Node, 4096)
	}
	n := &s.free[0]
	s.free = s.free[1:]
	return n
}

// fromRecord creates the node rec describes, without totals.
func fromRecord(slab *nodeSlab, rec *Record, parent *Node) *Node {
	n := slab.alloc()
	n.Name, n.Parent = rec.Name, parent
	n.mtime.Store(rec.MTime)
	var f uint32
	for _, m := range recFlags {
		if rec.Flags&m[1] != 0 {
			f |= m[0]
		}
	}
	if f&flagDir != 0 {
		f &^= flagLinked // only a file is a further hard link
	}
	n.flags.Store(f | uint32(rec.Tag)<<tagShift)
	if rec.Flags&RecDir == 0 {
		n.size.Store(rec.Size)
		n.alloc.Store(rec.Alloc)
	}
	return n
}

// checkRecord rejects records that cannot be part of a tree.
func checkRecord(rec *Record, created int) error {
	switch {
	case rec.Children < 0, rec.Children > 0 && rec.Flags&RecDir == 0:
		return fmt.Errorf("%w: a file with children", ErrCorrupt)
	case rec.Children > maxNodes-created:
		return fmt.Errorf("%w: too many nodes", ErrCorrupt)
	case rec.Size < 0 || rec.Alloc < 0:
		return fmt.Errorf("%w: negative size", ErrCorrupt)
	case created > 0 && !validName(rec.Name, false):
		return fmt.Errorf("%w: bad name %q", ErrCorrupt, rec.Name)
	}
	return nil
}

// validName reports whether name can be the name of an entry in a folder:
// not empty, "." or "..", and without NUL or "/" (or, for names from a
// Windows file system, "\" or ":" either). A name that is not would let a
// crafted snapshot make paths that lead out of its folder.
func validName(name string, windowsNames bool) bool {
	switch {
	case name == "", name == ".", name == "..", strings.ContainsAny(name, "\x00/"):
		return false
	case windowsNames && strings.ContainsAny(name, `\:`):
		return false
	}
	return true
}

// BuildOptions tune BuildWith.
type BuildOptions struct {
	// WindowsNames: the records come from a Windows file system, whose
	// names cannot contain "\" or ":", so a record with one is refused.
	WindowsNames bool
}

// Build reads a tree back from records in the order Export writes them.
// next fills in the next record; Build calls it exactly as many times as
// there are nodes, so the caller can check what follows. Names are checked
// as names of this system (BuildWith).
func Build(rootPath string, next func(rec *Record) error) (*Tree, error) {
	return BuildWith(rootPath, BuildOptions{WindowsNames: runtime.GOOS == "windows"}, next)
}

// BuildWith is Build with options.
func BuildWith(rootPath string, opts BuildOptions, next func(rec *Record) error) (*Tree, error) {
	var rec Record
	if err := next(&rec); err != nil {
		return nil, err
	}
	if rec.Flags&RecDir == 0 {
		return nil, fmt.Errorf("%w: the root is not a directory", ErrCorrupt)
	}
	if err := checkRecord(&rec, 0); err != nil {
		return nil, err
	}
	var slab nodeSlab
	t := &Tree{RootPath: rootPath, rules: patterns.Default()}
	root := fromRecord(&slab, &rec, nil)
	root.Name = rootPath
	t.Root = root
	t.nodes = append(t.nodes, root)

	type frame struct {
		n    *Node
		left int
		sums sums
	}
	stack := []frame{{n: root, left: rec.Children}}
	root.children = make([]*Node, 0, min(rec.Children, 1<<10))
	addLink := func(n *Node, target string) {
		if target == "" || n.flags.Load()&(flagLink|flagFollowed) == 0 {
			return
		}
		if t.linkTargets == nil {
			t.linkTargets = map[uint32]string{}
		}
		t.linkTargets[n.ID] = target
	}
	addLink(root, rec.LinkTarget)
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.left == 0 {
			// The directory is complete: its totals are its children's.
			n, s := top.n, top.sums
			n.size.Store(s.size)
			n.alloc.Store(s.alloc)
			n.files.Store(s.files)
			n.dirs.Store(s.dirs)
			stack = stack[:len(stack)-1]
			if len(stack) > 0 {
				stack[len(stack)-1].sums.add(contribution(RecDir, s))
			}
			continue
		}
		top.left--
		if err := next(&rec); err != nil {
			return nil, err
		}
		if err := checkRecord(&rec, len(t.nodes)); err != nil {
			return nil, err
		}
		if !validName(rec.Name, opts.WindowsNames) {
			return nil, fmt.Errorf("%w: bad name %q", ErrCorrupt, rec.Name)
		}
		n := fromRecord(&slab, &rec, top.n)
		n.ID = uint32(len(t.nodes))
		t.nodes = append(t.nodes, n)
		top.n.children = append(top.n.children, n)
		addLink(n, rec.LinkTarget)
		if rec.Flags&RecDir != 0 && rec.Children > 0 {
			if len(stack) >= MaxDepth {
				return nil, errTooDeep
			}
			n.children = make([]*Node, 0, min(rec.Children, 1<<10))
			stack = append(stack, frame{n: n, left: rec.Children})
			continue
		}
		top.sums.add(contribution(rec.Flags, sums{size: rec.Size, alloc: rec.Alloc}))
	}
	return t, nil
}

// Count returns the number of nodes in the tree that were not removed.
func (t *Tree) Count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	count := 0
	stack := []*Node{t.Root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		count++
		stack = append(stack, n.children...)
	}
	return count
}
