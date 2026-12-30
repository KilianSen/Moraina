package scan

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
)

// removedBit marks the IDs of nodes a Diff shows as removed: they exist
// only in the baseline. No tree has that many nodes (see maxNodes), so the
// IDs never name a node of the current tree, and every query and file
// action that looks them up in the tree finds nothing.
const removedBit uint32 = 1 << 31

// IsRemovedID reports whether id names a node that exists only in the
// baseline of a comparison.
func IsRemovedID(id uint32) bool { return id&removedBit != 0 }

// Change is how a node differs from the baseline it is compared with.
type Change struct {
	Size  int64 `json:"size"`
	Alloc int64 `json:"alloc"`
	Files int64 `json:"files"`
	// New: the node is not in the baseline.
	New bool `json:"new,omitempty"`
	// Removed: the node is only in the baseline; its sizes are negative.
	Removed bool `json:"removed,omitempty"`
}

func (c *Change) by(m Mode) int64 {
	if m == ModeAlloc {
		return c.Alloc
	}
	return c.Size
}

func (c *Change) add(o Change) {
	c.Size += o.Size
	c.Alloc += o.Alloc
	c.Files += o.Files
}

// baseTotals are a matched node's totals in the baseline.
type baseTotals struct{ size, alloc, files int64 }

// Diff compares a tree with a baseline (an earlier scan of the same folder)
// matched by path. It is built in one pass over the baseline's records, so
// the baseline tree is never held in memory: only its totals per matched
// node and the nodes that are gone.
type Diff struct {
	t       *Tree
	base    []baseTotals // by ID of the current tree
	matched []bool       // by ID of the current tree
	// removedKids lists, per directory of the current tree, its baseline
	// children that are gone. Each is a detached node with its subtree, its
	// ID marked with removedBit.
	removedKids map[*Node][]*Node
	removed     []*Node // by ID without removedBit
}

// diffBuilder reads the baseline's records for NewDiff.
type diffBuilder struct {
	d       *Diff
	next    func(*Record) error
	compare func(a, b string) int
	slab    nodeSlab
	created int
	depth   int // of the folder whose records are read: at most MaxDepth
}

// enter goes one folder deeper into the baseline, leave back up: the
// baseline is read recursively, so a crafted one nested too deeply is
// refused rather than exhausting the stack.
func (b *diffBuilder) enter() error {
	if b.depth >= MaxDepth {
		return errTooDeep
	}
	b.depth++
	return nil
}

func (b *diffBuilder) leave() { b.depth-- }

// NewDiff compares t with the baseline whose records next returns, in the
// order Export writes them. With foldCase, names that differ only in case
// are the same (Windows, macOS). The scan must be idle; writers (a live
// refresh, Remove) wait until NewDiff returns, but readers do not wait
// for them meanwhile. next is called exactly once per baseline node.
func NewDiff(t *Tree, foldCase bool, next func(*Record) error) (*Diff, error) {
	t.rlockLong()
	defer t.runlockLong()
	if len(t.nodes) >= maxNodes {
		return nil, errors.New("the tree is too large to compare")
	}
	d := &Diff{
		t:           t,
		base:        make([]baseTotals, len(t.nodes)),
		matched:     make([]bool, len(t.nodes)),
		removedKids: map[*Node][]*Node{},
	}
	b := &diffBuilder{d: d, next: next, compare: NameOrder}
	if foldCase {
		b.compare = compareFold
	}
	var rec Record
	if err := b.read(&rec); err != nil {
		return nil, err
	}
	if rec.Flags&RecDir == 0 {
		return nil, fmt.Errorf("%w: the root is not a directory", ErrCorrupt)
	}
	s, err := b.dir(t.Root, rec.Children)
	if err != nil {
		return nil, err
	}
	d.base[t.Root.ID] = baseTotals{s.size, s.alloc, s.files}
	d.matched[t.Root.ID] = true
	return d, nil
}

func (b *diffBuilder) read(rec *Record) error {
	if err := b.next(rec); err != nil {
		return err
	}
	if err := checkRecord(rec, b.created); err != nil {
		return err
	}
	b.created++
	return nil
}

// dir merges the count baseline children that follow with the children of
// the current directory cur, both sorted by name, and returns the
// baseline directory's totals.
func (b *diffBuilder) dir(cur *Node, count int) (sums, error) {
	if err := b.enter(); err != nil {
		return sums{}, err
	}
	defer b.leave()
	kids := slices.Clone(cur.children)
	slices.SortFunc(kids, byName)
	var total sums
	var rec Record
	j := 0
	for range count {
		if err := b.read(&rec); err != nil {
			return total, err
		}
		for j < len(kids) && b.compare(kids[j].Name, rec.Name) < 0 {
			j++ // a new node: not in the baseline
		}
		flags := rec.Flags
		var own sums
		var err error
		if j < len(kids) && b.compare(kids[j].Name, rec.Name) == 0 {
			if excludedEither(kids[j], &rec) {
				// Excluded now or then: not compared (see unmeasured).
				own, err = b.unmeasured(kids[j], &rec)
				flags = RecDir
			} else {
				own, err = b.match(kids[j], &rec)
			}
			j++
		} else {
			own, err = b.gone(cur, &rec, true)
		}
		if err != nil {
			return total, err
		}
		total.add(contribution(flags, own))
	}
	return total, nil
}

// match records the baseline totals of the current node c, whose baseline
// record is rec, and returns them.
func (b *diffBuilder) match(c *Node, rec *Record) (sums, error) {
	own := sums{size: rec.Size, alloc: rec.Alloc}
	var err error
	if rec.Flags&RecDir != 0 {
		if c.IsDir() {
			own, err = b.dir(c, rec.Children)
		} else {
			own, err = b.skip(rec.Children)
		}
	}
	b.d.base[c.ID] = baseTotals{own.size, own.alloc, own.files}
	b.d.matched[c.ID] = true
	return own, err
}

// excludedEither reports whether the folder c, matched with the baseline
// record rec, was excluded from either scan.
func excludedEither(c *Node, rec *Record) bool {
	return c.IsDir() && rec.Flags&RecDir != 0 && (c.has(flagExcluded) || rec.Flags&RecExcluded != 0)
}

// unmeasured matches a folder that one of the two scans excluded, so that
// its size is known in only one of them. Rather than show it as emptied
// or as all new, it counts as unchanged: the baseline is taken to have
// held what the current scan holds (nothing, if excluded now), for it and
// everything in it, and the parents' changes leave it out.
func (b *diffBuilder) unmeasured(c *Node, rec *Record) (sums, error) {
	if _, err := b.skip(rec.Children); err != nil {
		return sums{}, err
	}
	var mark func(n *Node)
	mark = func(n *Node) {
		if int(n.ID) < len(b.d.base) {
			b.d.base[n.ID] = baseTotals{n.size.Load(), n.alloc.Load(), n.files.Load()}
			b.d.matched[n.ID] = true
		}
		for _, k := range n.children {
			mark(k)
		}
	}
	mark(c)
	return sums{c.size.Load(), c.alloc.Load(), c.files.Load(), c.dirs.Load()}, nil
}

// gone adds the baseline node rec, which is no longer there, and its
// subtree below parent: a directory of the current tree if top, else a
// node that is gone too.
func (b *diffBuilder) gone(parent *Node, rec *Record, top bool) (sums, error) {
	if len(b.d.removed) >= maxNodes {
		return sums{}, fmt.Errorf("%w: too many nodes", ErrCorrupt)
	}
	n := fromRecord(&b.slab, rec, parent)
	n.ID = removedBit | uint32(len(b.d.removed))
	b.d.removed = append(b.d.removed, n)
	if top {
		b.d.removedKids[parent] = append(b.d.removedKids[parent], n)
	} else {
		parent.children = append(parent.children, n)
	}
	if rec.Flags&RecDir == 0 {
		return sums{size: rec.Size, alloc: rec.Alloc}, nil
	}
	if err := b.enter(); err != nil {
		return sums{}, err
	}
	defer b.leave()
	var own sums
	for range rec.Children {
		if err := b.read(rec); err != nil {
			return own, err
		}
		flags := rec.Flags
		s, err := b.gone(n, rec, false)
		if err != nil {
			return own, err
		}
		own.add(contribution(flags, s))
	}
	n.size.Store(own.size)
	n.alloc.Store(own.alloc)
	n.files.Store(own.files)
	n.dirs.Store(own.dirs)
	return own, nil
}

// skip reads count baseline records and their subtrees without keeping
// them, and returns their totals.
func (b *diffBuilder) skip(count int) (sums, error) {
	if err := b.enter(); err != nil {
		return sums{}, err
	}
	defer b.leave()
	var total sums
	var rec Record
	for range count {
		if err := b.read(&rec); err != nil {
			return total, err
		}
		flags := rec.Flags
		own := sums{size: rec.Size, alloc: rec.Alloc}
		if flags&RecDir != 0 {
			var err error
			if own, err = b.skip(rec.Children); err != nil {
				return total, err
			}
		}
		total.add(contribution(flags, own))
	}
	return total, nil
}

// lookup returns the node with the given ID, of the current tree or gone,
// or nil if there is none or it (or an ancestor) was removed since. Caller
// holds d.t.mu.
func (d *Diff) lookup(id uint32) *Node {
	if !IsRemovedID(id) {
		return d.t.lookup(id)
	}
	i := int(id &^ removedBit)
	if i >= len(d.removed) {
		return nil
	}
	n := d.removed[i]
	for p := n; p != nil; p = p.Parent {
		if p.has(flagRemoved) {
			return nil
		}
	}
	return n
}

// ownFiles is what a node adds to its parent's file count.
func ownFiles(n *Node) int64 {
	f, _ := n.counts()
	return f
}

// change returns how n differs from the baseline. Caller holds d.t.mu.
func (d *Diff) change(n *Node) Change {
	switch {
	case IsRemovedID(n.ID):
		return Change{Size: -n.size.Load(), Alloc: -n.alloc.Load(), Files: -ownFiles(n), Removed: true}
	case int(n.ID) >= len(d.matched) || !d.matched[n.ID]:
		return Change{Size: n.size.Load(), Alloc: n.alloc.Load(), Files: ownFiles(n), New: true}
	}
	b := d.base[n.ID]
	return Change{Size: n.size.Load() - b.size, Alloc: n.alloc.Load() - b.alloc, Files: n.files.Load() - b.files}
}

// item describes n with its change. Nodes that are gone show no size.
// Caller holds d.t.mu.
func (d *Diff) item(n *Node) Item {
	it := d.t.item(n)
	c := d.change(n)
	it.Change = &c
	if c.Removed {
		it.Size, it.Alloc, it.Files, it.Dirs = 0, 0, 0, 0
	}
	return it
}

// Change returns how the node with the given ID differs from the baseline.
func (d *Diff) Change(id uint32) (Change, bool) {
	d.t.mu.RLock()
	defer d.t.mu.RUnlock()
	n := d.lookup(id)
	if n == nil {
		return Change{}, false
	}
	return d.change(n), true
}

// Changes returns the changes of the nodes with the given IDs, a zero
// Change for unknown ones (for the treemap's colors).
func (d *Diff) Changes(ids []uint32) []Change {
	d.t.mu.RLock()
	defer d.t.mu.RUnlock()
	out := make([]Change, len(ids))
	for i, id := range ids {
		if n := d.lookup(id); n != nil {
			out[i] = d.change(n)
		}
	}
	return out
}

// Node describes one node, of the current tree or gone, with its change.
func (d *Diff) Node(id uint32) (Item, bool) {
	d.t.mu.RLock()
	defer d.t.mu.RUnlock()
	n := d.lookup(id)
	if n == nil {
		return Item{}, false
	}
	return d.item(n), true
}

// diffRanked is a child with what a sort of the comparison looks at.
type diffRanked struct {
	n      *Node
	size   int64 // in the query's mode; 0 for nodes that are gone
	change Change
}

// hidden reports whether n is left out of the views: the tree hides hidden
// items (Tree.SetShowHidden) and n is one, now or, for an item that is
// gone, in the baseline.
func (d *Diff) hidden(n *Node) bool {
	return d.t.hideHidden.Load() && n.has(flagHidden)
}

// children returns the children of n, those that are gone included, in
// the order of the query: by size, or by growth with byChange. Hidden
// items are left out while the tree hides them. Caller holds r.
func (d *Diff) children(r *reader, n *Node, m Mode, byChange bool) []diffRanked {
	gone := d.removedKids[n]
	r.visited(len(n.children) + len(gone))
	out := make([]diffRanked, 0, len(n.children)+len(gone))
	for _, k := range slices.Concat(n.children, gone) {
		if d.hidden(k) {
			continue
		}
		x := diffRanked{n: k, change: d.change(k)}
		if !x.change.Removed {
			x.size = k.sizeBy(m)
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b diffRanked) int {
		if byChange {
			if c := cmp.Compare(b.change.by(m), a.change.by(m)); c != 0 {
				return c
			}
		}
		return compareRanked(ranked{a.n, a.size}, ranked{b.n, b.size})
	})
	return out
}

// Rows is Tree.Rows for a comparison: every item carries its change, and
// the baseline's items that are gone are listed too, with no size (and can
// be expanded). With byChange, children are sorted by growth, largest
// first, instead of by size.
func (d *Diff) Rows(expanded map[uint32]bool, m Mode, limit int, byChange bool) []Item {
	r := d.t.rlock()
	defer r.unlock()
	root := d.item(d.t.Root)
	root.Expanded = expanded[root.ID]
	root.ParentSize = root.sizeBy(m)
	rows := []Item{root}
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		kids := d.children(r, n, m, byChange)
		parentSize := n.sizeBy(m)
		if IsRemovedID(n.ID) {
			parentSize = 0
		}
		top := kids[:min(limit, len(kids))]
		for _, k := range top {
			it := d.item(k.n)
			it.Depth = depth
			it.ParentSize = parentSize
			it.Expanded = it.HasChildren && expanded[it.ID]
			rows = append(rows, it)
			if it.Expanded {
				walk(k.n, depth+1)
			}
		}
		if rest := kids[len(top):]; len(rest) > 0 {
			more := Item{
				ID: n.ID, Parent: n.ID, Name: fmt.Sprintf("%d more items", len(rest)),
				Depth: depth, ParentSize: parentSize, More: len(rest), Change: &Change{},
			}
			for _, k := range rest {
				if !k.change.Removed {
					more.Size += k.n.size.Load()
					more.Alloc += k.n.alloc.Load()
					f, dirs := k.n.counts()
					more.Files += f
					more.Dirs += dirs
				}
				more.Change.add(k.change)
			}
			rows = append(rows, more)
		}
	}
	if root.Expanded {
		walk(d.t.Root, 1)
	}
	return rows
}

// GrowthItem is an entry of the list of what grew most.
type GrowthItem struct {
	ID     uint32 `json:"id"`
	Name   string `json:"name"`
	Dir    string `json:"dir"` // the folder it is in
	IsDir  bool   `json:"isDir"`
	Size   int64  `json:"size"`
	Alloc  int64  `json:"alloc"`
	Change Change `json:"change"`
}

// GrewMost returns the items below id that grew most, largest growth
// first: files that grew or are new, new folders as a whole, and folders
// whose growth is spread out (no single item in them accounts for half of
// it), such as a cache that gained many small files. A folder whose growth
// comes from one item is not listed itself: that item, or one in it, is.
func (d *Diff) GrewMost(id uint32, limit int, m Mode) []GrowthItem {
	if limit <= 0 {
		return nil
	}
	r := d.t.rlock()
	start := d.lookup(id)
	if start == nil || IsRemovedID(id) {
		r.unlock()
		return nil
	}
	type cand struct {
		n      *Node
		growth int64
	}
	h := newPQueue(func(a, b cand) bool {
		return a.growth < b.growth || a.growth == b.growth && NameOrder(a.n.Name, b.n.Name) > 0
	})
	offer := func(n *Node, growth int64) {
		switch {
		case growth <= 0:
		case h.len() < limit:
			h.push(cand{n, growth})
		case growth > h.top().growth:
			h.replaceTop(cand{n, growth})
		}
	}
	stack := []*Node{start}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		r.visited(len(n.children))
		var biggest int64
		for _, k := range n.children {
			if d.hidden(k) {
				// Not listed; a folder that grew by it may be, as growth
				// spread over what it holds.
				continue
			}
			c := d.change(k)
			g := c.by(m)
			biggest = max(biggest, g)
			switch {
			case k.has(flagLink):
			case c.New || !k.IsDir():
				offer(k, g)
			default:
				stack = append(stack, k)
			}
		}
		if n != start {
			if c := d.change(n); c.by(m) > 0 && 2*biggest < c.by(m) {
				offer(n, c.by(m))
			}
		}
	}
	r.unlock()

	items := h.items
	slices.SortFunc(items, func(a, b cand) int {
		if c := cmp.Compare(b.growth, a.growth); c != 0 {
			return c
		}
		return NameOrder(a.n.Name, b.n.Name)
	})
	d.t.mu.RLock()
	defer d.t.mu.RUnlock()
	out := make([]GrowthItem, len(items))
	for i, x := range items {
		n := x.n
		out[i] = GrowthItem{
			ID: n.ID, Name: n.Name, Dir: d.t.path(n.Parent), IsDir: n.IsDir(),
			Size: n.size.Load(), Alloc: n.alloc.Load(), Change: d.change(n),
		}
	}
	return out
}
