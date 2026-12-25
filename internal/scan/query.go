package scan

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"moraina/internal/patterns"
)

// Item describes one node for the UI. Rows of the tree view also carry
// their depth and whether they are expanded; a row with More > 0 stands for
// the smaller siblings that were left out.
type Item struct {
	ID         uint32 `json:"id"`
	Parent     uint32 `json:"parent"` // the root is its own parent
	Name       string `json:"name"`
	IsDir      bool   `json:"isDir"`
	Size       int64  `json:"size"`
	Alloc      int64  `json:"alloc"`
	Files      int64  `json:"files"`
	Dirs       int64  `json:"dirs"`
	MTime      int64  `json:"mtime"`
	Error      bool   `json:"error"`
	Link       bool   `json:"link"`
	LinkTarget string `json:"linkTarget"` // where a link points, if known
	Mount      bool   `json:"mount"`
	// Cloud marks a cloud placeholder (OneDrive and the like): a file whose
	// data is not on this disk, or a directory that was not read so as not
	// to download it.
	Cloud bool `json:"cloud,omitempty"`
	// Hidden marks a hidden or system file or folder.
	Hidden bool `json:"hidden,omitempty"`
	// Excluded marks a folder excluded from the scan: not read, no size.
	Excluded bool `json:"excluded,omitempty"`
	// Followed marks a link (Link is set too) whose target folder was
	// scanned: its size is the target's.
	Followed bool `json:"followed,omitempty"`
	// Linked marks a file that is a further hard link of data counted on
	// another node: it allocates nothing here.
	Linked      bool `json:"linked,omitempty"`
	HasChildren bool `json:"hasChildren"`
	// Tag is the cleanup rule that matched the node (see patterns.Rule.Tag),
	// or 0. It sits in the padding after the flags, so rows do not grow.
	Tag        patterns.Tag `json:"tag,omitempty"`
	Depth      int          `json:"depth"`
	Expanded   bool         `json:"expanded"`
	ParentSize int64        `json:"parentSize"` // in the requested mode, for percent bars
	More       int          `json:"more"`
	// Change is set while the scan is compared with a baseline (Diff.Rows).
	Change *Change `json:"change,omitempty"`
}

// item describes n. Caller holds t.mu.
func (t *Tree) item(n *Node) Item {
	parent := n.ID
	if n.Parent != nil {
		parent = n.Parent.ID
	}
	return Item{
		ID:          n.ID,
		Parent:      parent,
		Name:        n.Name,
		IsDir:       n.IsDir(),
		Size:        n.size.Load(),
		Alloc:       n.alloc.Load(),
		Files:       n.files.Load(),
		Dirs:        n.dirs.Load(),
		MTime:       n.MTime(),
		Error:       n.has(flagErr),
		Link:        n.has(flagLink | flagFollowed),
		LinkTarget:  t.linkTargets[n.ID],
		Mount:       n.has(flagMount),
		Cloud:       n.has(flagCloud),
		Hidden:      n.has(flagHidden),
		Excluded:    n.has(flagExcluded),
		Followed:    n.has(flagFollowed),
		Linked:      n.has(flagLinked),
		HasChildren: len(n.children) > 0,
		Tag:         n.tag(),
	}
}

func (it *Item) sizeBy(m Mode) int64 {
	if m == ModeAlloc {
		return it.Alloc
	}
	return it.Size
}

// sortedChildren returns the children of n in compareRanked order. Caller
// holds r.
func (t *Tree) sortedChildren(r *reader, n *Node, m Mode) []Item {
	top, _ := topChildren(r, n, m, len(n.children), nil)
	items := make([]Item, len(top))
	for i, k := range top {
		items[i] = t.item(k.n)
	}
	return items
}

// Node returns one item, or false if the ID is unknown.
func (t *Tree) Node(id uint32) (Item, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	n := t.lookup(id)
	if n == nil {
		return Item{}, false
	}
	return t.item(n), true
}

// Rows flattens the tree for a virtualized tree view: the root, and the
// children of every expanded directory, largest first. At most limit
// children are listed per directory; the rest become one "More" row.
func (t *Tree) Rows(expanded map[uint32]bool, m Mode, limit int) []Item {
	return t.RowsBy(expanded, m, limit, SortSize)
}

// RowsBy is Rows with the children of each folder ordered by key: the limit
// largest by key are listed, the others make up the "more items" row.
func (t *Tree) RowsBy(expanded map[uint32]bool, m Mode, limit int, key SortKey) []Item {
	r := t.rlock()
	defer r.unlock()
	root := t.item(t.Root)
	root.Expanded = expanded[root.ID]
	root.ParentSize = root.sizeBy(m)
	rows := []Item{root}
	keep := t.visible()
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		var top []ranked
		var rest totals
		if key == SortSize {
			top, rest = topChildren(r, n, m, limit, keep)
		} else {
			top, rest = topChildrenBy(r, n, m, key, limit, keep)
		}
		// The parent is read after its children: the scanner adds to a
		// directory before its ancestors, so read the other way round a
		// child could exceed its parent. Clamping to the children's sum
		// covers what was added in between.
		parentSize := rest.sizeInMode
		for _, k := range top {
			parentSize += k.size
		}
		parentSize = max(parentSize, n.sizeBy(m))
		for _, k := range top {
			it := t.item(k.n)
			it.Depth = depth
			it.ParentSize = parentSize
			it.Expanded = it.HasChildren && expanded[it.ID]
			rows = append(rows, it)
			if it.Expanded {
				walk(k.n, depth+1)
			}
		}
		if rest.count > 0 {
			rows = append(rows, Item{
				ID: n.ID, Parent: n.ID, Name: fmt.Sprintf("%d more items", rest.count),
				Size: rest.size, Alloc: rest.alloc, Files: rest.files, Dirs: rest.dirs,
				Depth: depth, ParentSize: parentSize, More: rest.count,
			})
		}
	}
	if root.Expanded {
		walk(t.Root, 1)
	}
	return rows
}

// Ancestors returns the IDs from the root down to the node's parent.
func (t *Tree) Ancestors(id uint32) []uint32 {
	n := t.Get(id)
	if n == nil {
		return nil
	}
	var ids []uint32
	for p := n.Parent; p != nil; p = p.Parent {
		ids = append(ids, p.ID)
	}
	slices.Reverse(ids)
	return ids
}

// Crumb is one element of a breadcrumb path.
type Crumb struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
}

// Breadcrumbs returns the path from the root to id, inclusive.
func (t *Tree) Breadcrumbs(id uint32) []Crumb {
	n := t.Get(id)
	var out []Crumb
	for ; n != nil; n = n.Parent {
		out = append(out, Crumb{n.ID, n.Name})
	}
	slices.Reverse(out)
	return out
}

// TMNode is a node of the treemap. Directories whose children are included
// carry them in C; leaves carry their size in V. Other > 0 marks a node
// that stands for that many small siblings.
type TMNode struct {
	ID    uint32    `json:"id"`
	Name  string    `json:"name"`
	V     int64     `json:"v"`
	Dir   bool      `json:"dir,omitempty"`
	Other int       `json:"other,omitempty"`
	C     []*TMNode `json:"c,omitempty"`
	// T is a modification time, unix seconds, set by TreemapAges only.
	T int64 `json:"t,omitempty"`
}

// Treemap returns the subtree under id for drawing. Directories are
// expanded largest first, so the detail budget (maxNodes) is spread evenly
// instead of being used up by the first branches. Items smaller than
// rootSize/minFraction, and those left over once the budget is used up,
// are merged into one node per directory.
func (t *Tree) Treemap(id uint32, m Mode) *TMNode {
	return t.treemap(id, m, 12000)
}

func (t *Tree) treemap(id uint32, m Mode, maxNodes int) *TMNode {
	const (
		minFraction = 40000
		maxDepth    = 24
	)
	r := t.rlock()
	defer r.unlock()
	root := t.lookup(id)
	if root == nil {
		return nil
	}
	rootSize := root.sizeBy(m)
	minSize := max(rootSize/minFraction, 1)
	hide := t.hideHidden.Load()
	out := &TMNode{ID: root.ID, Name: root.Name, V: rootSize, Dir: root.IsDir()}

	q := newPQueue(func(a, b tmPending) bool { return a.tm.V > b.tm.V })
	q.push(tmPending{out, root, 0})
	count := 1
	for q.len() > 0 && count < maxNodes {
		p := q.pop()
		if p.depth >= maxDepth || len(p.n.children) == 0 {
			continue
		}
		// Small items are merged without being sorted. Of the others, as
		// many as the budget allows are drawn, keeping one node for the
		// rest.
		var small totals
		keep := func(x ranked) bool {
			switch {
			case hide && x.n.has(flagHidden):
				return false
			case x.size <= 0:
				return false
			case x.size < minSize:
				small.add(x.n, x.size)
				return false
			}
			return true
		}
		top, rest := topChildren(r, p.n, m, maxNodes-count-1, keep)
		for _, k := range top {
			c := &TMNode{ID: k.n.ID, Name: k.n.Name, V: k.size, Dir: k.n.IsDir()}
			p.tm.C = append(p.tm.C, c)
			count++
			if c.Dir && len(k.n.children) > 0 {
				q.push(tmPending{c, k.n, p.depth + 1})
			}
		}
		if n := small.count + rest.count; n > 0 {
			label := "%d small items"
			if rest.count > 0 {
				label = "%d other items" // includes items too large to call small
			}
			p.tm.C = append(p.tm.C, &TMNode{ID: p.n.ID, Name: fmt.Sprintf(label, n), V: small.sizeInMode + rest.sizeInMode, Other: n})
			count++
		}
	}
	return out
}

type tmPending struct {
	tm    *TMNode
	n     *Node
	depth int
}

// FileItem is an entry of the largest-files list.
type FileItem struct {
	ID    uint32 `json:"id"`
	Name  string `json:"name"`
	Dir   string `json:"dir"`
	Size  int64  `json:"size"`
	Alloc int64  `json:"alloc"`
	MTime int64  `json:"mtime"`
}

// walkFiles calls fn for every file below n, leaving out hidden files and
// folders if skipHidden. Caller holds r.
func walkFiles(r *reader, n *Node, skipHidden bool, fn func(*Node)) {
	stack := []*Node{n}
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		r.visited(len(d.children))
		for _, c := range d.children {
			switch {
			case skipHidden && c.has(flagHidden):
			case c.IsDir():
				stack = append(stack, c)
			case !c.has(flagLink):
				fn(c)
			}
		}
	}
}

// TopFiles returns the largest limit files below id, largest first.
func (t *Tree) TopFiles(id uint32, limit int, m Mode) []FileItem {
	if limit <= 0 {
		return nil
	}
	r := t.rlock()
	n := t.lookup(id)
	if n == nil {
		r.unlock()
		return nil
	}
	// A heap of the largest files so far, with the smallest on top.
	h := newPQueue(func(a, b ranked) bool { return compareRanked(a, b) > 0 })
	walkFiles(r, n, t.hideHidden.Load(), func(f *Node) {
		x := ranked{f, f.sizeBy(m)}
		if h.len() < limit {
			h.push(x)
		} else if x.size >= h.top().size && compareRanked(x, h.top()) < 0 {
			h.replaceTop(x)
		}
	})
	r.unlock()

	files := h.items
	slices.SortFunc(files, compareRanked)
	out := make([]FileItem, len(files))
	for i, x := range files {
		f := x.n
		out[i] = FileItem{ID: f.ID, Name: f.Name, Dir: t.path(f.Parent), Size: f.Size(), Alloc: f.Alloc(), MTime: f.MTime()}
	}
	return out
}

// ExtStat sums up the files of one extension.
type ExtStat struct {
	Ext   string `json:"ext"`
	Size  int64  `json:"size"`
	Alloc int64  `json:"alloc"`
	Count int64  `json:"count"`
}

// maxExtLen is the longest extension grouped by itself; longer ones are
// more likely parts of a name ("report.final-version-2") and go to "".
const maxExtLen = 16

// extOf returns the lowercase extension of a file name in buf, or nil if
// it has none: dotfiles such as ".bashrc" or ".DS_Store", names ending in
// a dot, and overly long extensions have none.
func extOf(name string, buf *[maxExtLen]byte) []byte {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 || i == len(name)-1 || len(name)-i > maxExtLen {
		return nil
	}
	ext := buf[:len(name)-i]
	for j := range ext {
		c := name[i+j]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		ext[j] = c
	}
	return ext
}

// Extensions groups the files below id by extension, largest first.
func (t *Tree) Extensions(id uint32, m Mode) []ExtStat {
	r := t.rlock()
	n := t.lookup(id)
	if n == nil {
		r.unlock()
		return nil
	}
	stats := map[string]*ExtStat{}
	var buf [maxExtLen]byte
	walkFiles(r, n, false, func(f *Node) {
		ext := extOf(f.Name, &buf)
		s := stats[string(ext)] // does not allocate
		if s == nil {
			s = &ExtStat{Ext: string(ext)}
			stats[s.Ext] = s
		}
		s.Size += f.Size()
		s.Alloc += f.Alloc()
		s.Count++
	})
	r.unlock()

	out := make([]ExtStat, 0, len(stats))
	for _, s := range stats {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b ExtStat) int {
		c := cmp.Compare(b.Size, a.Size)
		if m == ModeAlloc {
			c = cmp.Compare(b.Alloc, a.Alloc)
		}
		if c != 0 {
			return c
		}
		return strings.Compare(a.Ext, b.Ext)
	})
	return out
}
