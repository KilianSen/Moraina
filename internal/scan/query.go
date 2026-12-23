package scan

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"diskvis/internal/patterns"
)

// Item describes one node for the UI. Rows of the tree view also carry
// their depth and whether they are expanded; a row with More > 0 stands for
// the smaller siblings that were left out.
type Item struct {
	ID          uint32 `json:"id"`
	Parent      uint32 `json:"parent"` // the root is its own parent
	Name        string `json:"name"`
	IsDir       bool   `json:"isDir"`
	Size        int64  `json:"size"`
	Alloc       int64  `json:"alloc"`
	Files       int64  `json:"files"`
	Dirs        int64  `json:"dirs"`
	MTime       int64  `json:"mtime"`
	Error       bool   `json:"error"`
	Link        bool   `json:"link"`
	LinkTarget  string `json:"linkTarget"` // where a link points, if known
	Mount       bool   `json:"mount"`
	HasChildren bool   `json:"hasChildren"`
	// Tag is the cleanup rule that matched the node (see patterns.Rule.Tag),
	// or 0. It sits in the padding after the flags, so rows do not grow.
	Tag        patterns.Tag `json:"tag,omitempty"`
	Depth      int          `json:"depth"`
	Expanded   bool         `json:"expanded"`
	ParentSize int64        `json:"parentSize"` // in the requested mode, for percent bars
	More       int          `json:"more"`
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
		MTime:       n.MTime,
		Error:       n.has(flagErr),
		Link:        n.has(flagLink),
		LinkTarget:  t.linkTargets[n.ID],
		Mount:       n.has(flagMount),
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

// sortedChildren snapshots the children of n, largest first. Caller holds t.mu.
func (t *Tree) sortedChildren(n *Node, m Mode) []Item {
	items := make([]Item, len(n.children))
	for i, c := range n.children {
		items[i] = t.item(c)
	}
	slices.SortFunc(items, func(a, b Item) int {
		if c := cmp.Compare(b.sizeBy(m), a.sizeBy(m)); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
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
	t.mu.RLock()
	defer t.mu.RUnlock()
	root := t.item(t.Root)
	root.Expanded = expanded[root.ID]
	root.ParentSize = root.sizeBy(m)
	rows := []Item{root}
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		parentSize := n.sizeBy(m)
		kids := t.sortedChildren(n, m)
		for i := range kids {
			if i == limit {
				rest := Item{ID: n.ID, Name: fmt.Sprintf("%d more items", len(kids)-limit), Depth: depth, ParentSize: parentSize, More: len(kids) - limit}
				for j := range kids[limit:] {
					r := &kids[limit+j]
					rest.Size += r.Size
					rest.Alloc += r.Alloc
					rest.Files += r.Files
				}
				rows = append(rows, rest)
				break
			}
			k := &kids[i]
			k.Depth = depth
			k.ParentSize = parentSize
			k.Expanded = k.HasChildren && expanded[k.ID]
			rows = append(rows, *k)
			if k.Expanded {
				walk(t.nodes[k.ID], depth+1)
			}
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
}

// Treemap returns the subtree under id for drawing. Directories are
// expanded largest first, so the detail budget (maxNodes) is spread evenly
// instead of being used up by the first branches. Items smaller than
// rootSize/minFraction are merged into one "small items" node per directory.
func (t *Tree) Treemap(id uint32, m Mode) *TMNode {
	const (
		minFraction = 40000
		maxDepth    = 24
		maxNodes    = 12000
	)
	t.mu.RLock()
	defer t.mu.RUnlock()
	root := t.lookup(id)
	if root == nil {
		return nil
	}
	rootItem := t.item(root)
	minSize := max(rootItem.sizeBy(m)/minFraction, 1)
	out := &TMNode{ID: rootItem.ID, Name: rootItem.Name, V: rootItem.sizeBy(m), Dir: rootItem.IsDir}

	q := newPQueue(func(a, b tmPending) bool { return a.tm.V > b.tm.V })
	q.push(tmPending{out, root, 0})
	count := 1
	for q.len() > 0 && count < maxNodes {
		p := q.pop()
		if p.depth >= maxDepth || len(p.n.children) == 0 {
			continue
		}
		var restSize int64
		var restCount int
		kids := t.sortedChildren(p.n, m)
		for i := range kids {
			k := &kids[i]
			s := k.sizeBy(m)
			if s <= 0 {
				continue
			}
			if s < minSize || count >= maxNodes {
				restSize += s
				restCount++
				continue
			}
			c := &TMNode{ID: k.ID, Name: k.Name, V: s, Dir: k.IsDir}
			p.tm.C = append(p.tm.C, c)
			count++
			if k.IsDir && k.HasChildren {
				q.push(tmPending{c, t.nodes[k.ID], p.depth + 1})
			}
		}
		if restCount > 0 {
			p.tm.C = append(p.tm.C, &TMNode{ID: p.n.ID, Name: fmt.Sprintf("%d small items", restCount), V: restSize, Other: restCount})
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

// walkFiles calls fn for every file below n. Caller holds t.mu.
func walkFiles(n *Node, fn func(*Node)) {
	stack := []*Node{n}
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range d.children {
			switch {
			case c.IsDir():
				stack = append(stack, c)
			case !c.has(flagLink):
				fn(c)
			}
		}
	}
}

// TopFiles returns the largest n files below id.
func (t *Tree) TopFiles(id uint32, limit int, m Mode) []FileItem {
	t.mu.RLock()
	n := t.lookup(id)
	if n == nil {
		t.mu.RUnlock()
		return nil
	}
	// A min-heap of the largest files so far: the smallest is on top.
	h := newPQueue(func(a, b *Node) bool { return a.sizeBy(m) < b.sizeBy(m) })
	walkFiles(n, func(f *Node) {
		if h.len() < limit {
			h.push(f)
		} else if f.sizeBy(m) > h.top().sizeBy(m) {
			h.replaceTop(f)
		}
	})
	t.mu.RUnlock()

	out := make([]FileItem, h.len())
	for i := len(out) - 1; i >= 0; i-- {
		f := h.pop()
		out[i] = FileItem{ID: f.ID, Name: f.Name, Dir: t.path(f.Parent), Size: f.Size(), Alloc: f.Alloc(), MTime: f.MTime}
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

// Extensions groups the files below id by extension, largest first.
func (t *Tree) Extensions(id uint32, m Mode) []ExtStat {
	t.mu.RLock()
	n := t.lookup(id)
	if n == nil {
		t.mu.RUnlock()
		return nil
	}
	stats := map[string]*ExtStat{}
	walkFiles(n, func(f *Node) {
		ext := strings.ToLower(filepath.Ext(f.Name))
		if ext == "" || ext == f.Name || len(ext) > 16 {
			ext = ""
		}
		s := stats[ext]
		if s == nil {
			s = &ExtStat{Ext: ext}
			stats[ext] = s
		}
		s.Size += f.Size()
		s.Alloc += f.Alloc()
		s.Count++
	})
	t.mu.RUnlock()

	out := make([]ExtStat, 0, len(stats))
	for _, s := range stats {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b ExtStat) int {
		if m == ModeAlloc {
			return cmp.Compare(b.Alloc, a.Alloc)
		}
		return cmp.Compare(b.Size, a.Size)
	})
	return out
}
