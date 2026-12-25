package scan

import (
	"path/filepath"
	"strings"
)

// Renames during a live refresh.
//
// A refresh sees a renamed file or folder as one name gone and another
// new: the old node is removed and a new one, with a new ID, added (a
// renamed folder is scanned again in full). Node names and parents never
// change (lock-free readers rely on it: Tree.path), so the old IDs cannot
// be kept. Instead the refresh tells which new node each old one became,
// for the renames the change notification reported as such: the UI moves
// what it holds by ID (the expanded folders, the selection, the folder
// shown) over to the new IDs, and the renamed folder does not collapse.

// Rename is a rename or move the change notification reported: what was
// at From is at To now.
type Rename struct {
	From, To string
}

// Moved says that the node From became the node To in a refresh: the
// same file or folder under another name or in another folder.
type Moved struct {
	From uint32 `json:"from"`
	To   uint32 `json:"to"`
}

// renamed is a rename to map once the refresh ran: the old nodes by
// their path below the renamed one ("" for itself).
type renamed struct {
	to   string
	dir  bool
	olds []oldNode
}

type oldNode struct {
	rel string // relative to the renamed node, "/"-separated
	id  uint32
	dir bool
}

// beforeRenames records the nodes of the renamed files and folders, and
// the folders below the renamed folders (what the UI may hold expanded),
// at most maxRefreshIDs in all, before the refresh removes them.
func (t *Tree) beforeRenames(renames []Rename) []renamed {
	if len(renames) == 0 {
		return nil
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	var out []renamed
	budget := maxRefreshIDs
	for _, rn := range renames {
		n := t.nodeAt(rn.From)
		if n == nil || n.Parent == nil || budget <= 0 {
			continue
		}
		r := renamed{to: rn.To, dir: n.IsDir()}
		type at struct {
			n   *Node
			rel string
		}
		stack := []at{{n, ""}}
		for len(stack) > 0 && budget > 0 {
			x := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			r.olds = append(r.olds, oldNode{rel: x.rel, id: x.n.ID, dir: x.n.IsDir()})
			budget--
			for _, c := range x.n.children {
				if c.flags.Load()&(flagDir|flagRemoved) == flagDir {
					rel := c.Name
					if x.rel != "" {
						rel = x.rel + "/" + c.Name
					}
					stack = append(stack, at{c, rel})
				}
			}
		}
		out = append(out, r)
	}
	return out
}

// afterRenames returns the old nodes that the refresh removed and the new
// nodes they became: at the same place below the renamed node's new path,
// of the same kind (file or folder).
func (t *Tree) afterRenames(rs []renamed) []Moved {
	if len(rs) == 0 {
		return nil
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	var out []Moved
	for _, r := range rs {
		top := t.nodeAt(r.to)
		if top == nil || top.IsDir() != r.dir || t.lookup(r.olds[0].id) != nil {
			continue // not there, something else, or the old one stayed (no rename after all)
		}
		for _, o := range r.olds {
			n := top
			if o.rel != "" {
				for name := range strings.SplitSeq(o.rel, "/") {
					if n = childNamed(n, name); n == nil {
						break
					}
				}
			}
			if n != nil && n.ID != o.id && n.IsDir() == o.dir && t.lookup(o.id) == nil {
				out = append(out, Moved{From: o.id, To: n.ID})
			}
		}
	}
	return out
}

// nodeAt returns the node at path, nil if the tree has none there (or
// only below something the scan did not read). Caller holds t.mu.
func (t *Tree) nodeAt(path string) *Node {
	rel, ok := t.relPath(path)
	if !ok {
		return nil
	}
	n := t.Root
	if rel == "." {
		return n
	}
	for name := range strings.SplitSeq(rel, string(filepath.Separator)) {
		if n = childNamed(n, name); n == nil || n.has(flagRemoved) {
			return nil
		}
	}
	return n
}
