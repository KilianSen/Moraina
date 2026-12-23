package scan

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// yieldEvery is how many nodes a long read visits before it briefly drops
// the read lock. A waiting writer (the scanner attaching a directory) then
// gets in, instead of stalling the scan, and with it every other reader,
// until a walk over millions of nodes is over.
const yieldEvery = 1 << 14

// reader holds Tree.mu for reading and lets writers in now and then. Node
// names, parents and IDs never change, and children slices are replaced,
// never modified, so slices and nodes read before a yield stay valid.
type reader struct {
	t    *Tree
	left int
}

func (t *Tree) rlock() *reader {
	t.mu.RLock()
	return &reader{t: t, left: yieldEvery}
}

func (r *reader) unlock() { r.t.mu.RUnlock() }

// visited counts n visited nodes and yields once enough were visited.
func (r *reader) visited(n int) {
	r.left -= n
	if r.left > 0 {
		return
	}
	r.t.mu.RUnlock()
	r.t.mu.RLock()
	r.left = yieldEvery
}

// ranked is a node with its size snapshotted, so that a sort sees one
// consistent value while the scanner keeps adding to the node.
type ranked struct {
	n    *Node
	size int64
}

// compareRanked orders largest first, then by name ignoring case, then by
// name and ID, so equal sizes do not swap places between two queries.
func compareRanked(a, b ranked) int {
	if c := cmp.Compare(b.size, a.size); c != 0 {
		return c
	}
	if c := compareFold(a.n.Name, b.n.Name); c != 0 {
		return c
	}
	if c := strings.Compare(a.n.Name, b.n.Name); c != 0 {
		return c
	}
	return cmp.Compare(a.n.ID, b.n.ID)
}

// compareFold compares a and b as if both were lowercase, without
// allocating.
func compareFold(a, b string) int {
	for a != "" && b != "" {
		ra, rb := rune(a[0]), rune(b[0])
		na, nb := 1, 1
		if ra < utf8.RuneSelf && rb < utf8.RuneSelf {
			if 'A' <= ra && ra <= 'Z' {
				ra += 'a' - 'A'
			}
			if 'A' <= rb && rb <= 'Z' {
				rb += 'a' - 'A'
			}
		} else {
			ra, na = utf8.DecodeRuneInString(a)
			rb, nb = utf8.DecodeRuneInString(b)
			ra, rb = unicode.ToLower(ra), unicode.ToLower(rb)
		}
		if ra != rb {
			return cmp.Compare(ra, rb)
		}
		a, b = a[na:], b[nb:]
	}
	return cmp.Compare(len(a), len(b))
}

// counts returns what n adds to its parent's file and directory counts,
// the way the scanner counted it: a file is one file, a directory it
// is one directory plus its subtree (none for a cloud-only directory, which
// is not descended into), and links, mount points and excluded folders
// count nothing.
func (n *Node) counts() (files, dirs int64) {
	switch f := n.flags.Load(); {
	case f&(flagLink|flagMount|flagExcluded) != 0:
		return 0, 0
	case f&flagDir != 0:
		return n.files.Load(), n.dirs.Load() + 1
	default:
		return 1, 0
	}
}

// totals sums up nodes left out of a listing.
type totals struct {
	count               int
	size, alloc         int64
	files, dirs         int64
	maxSize, sizeInMode int64 // in the mode of the query
}

func (s *totals) add(n *Node, sizeInMode int64) {
	s.count++
	s.size += n.size.Load()
	s.alloc += n.alloc.Load()
	f, d := n.counts()
	s.files += f
	s.dirs += d
	s.sizeInMode += sizeInMode
	s.maxSize = max(s.maxSize, sizeInMode)
}

// topChildren returns the k first children of n in compareRanked order,
// sorted, and the totals of the others. Only k nodes are ever sorted, so a
// directory with half a million entries costs one pass over them. Caller
// holds r.
func topChildren(r *reader, n *Node, m Mode, k int, keep func(ranked) bool) ([]ranked, totals) {
	kids := n.children
	r.visited(len(kids))
	var rest totals
	if k >= len(kids) {
		// All of them: a plain sort is faster than a heap.
		all := make([]ranked, 0, len(kids))
		for _, c := range kids {
			if x := (ranked{c, c.sizeBy(m)}); keep == nil || keep(x) {
				all = append(all, x)
			}
		}
		slices.SortFunc(all, compareRanked)
		return all, rest
	}
	// A heap of the best k so far, with the worst on top.
	h := newPQueue(func(a, b ranked) bool { return compareRanked(a, b) > 0 })
	h.items = make([]ranked, 0, min(k, len(kids)))
	for _, c := range kids {
		x := ranked{c, c.sizeBy(m)}
		switch {
		case keep != nil && !keep(x):
			continue
		case k <= 0:
			rest.add(c, x.size)
		case h.len() < k:
			h.push(x)
		case compareRanked(x, h.top()) < 0:
			out := h.top()
			rest.add(out.n, out.size)
			h.replaceTop(x)
		default:
			rest.add(c, x.size)
		}
	}
	top := h.items
	slices.SortFunc(top, compareRanked)
	return top, rest
}
