package scan

import (
	"cmp"
	"path/filepath"
	"slices"
)

// Entry is what one tree says about a path in a Comparison.
type Entry struct {
	Size  int64  `json:"size"`
	Alloc int64  `json:"alloc"`
	Files int64  `json:"files"`
	Dirs  int64  `json:"dirs"`
	Kind  string `json:"kind"` // "file", "dir", "link", "mount", "cloud"; "" if missing
}

// PathDiff is a path the two trees of a Comparison disagree on.
type PathDiff struct {
	Path string `json:"path"` // relative to the roots
	A    Entry  `json:"a"`
	B    Entry  `json:"b"`
}

// Comparison is the outcome of CompareTrees.
type Comparison struct {
	A, B Entry // the roots
	// Diffs lists the paths that differ, largest difference first: entries
	// only one tree has (whole subtrees counted once, at their top), files
	// whose sizes differ, and entries of different kinds. Folders whose
	// totals differ only because of what is below them are not listed.
	Diffs []PathDiff
	// Count is the number of differences, of which Diffs holds the first.
	Count int
}

// CompareTrees compares two finished scans of the same folder (by
// listing and from the MFT, say) entry by entry, by name. limit caps
// Diffs (0 = all).
func CompareTrees(a, b *Tree, limit int) Comparison {
	a.mu.RLock()
	defer a.mu.RUnlock()
	b.mu.RLock()
	defer b.mu.RUnlock()
	c := Comparison{A: entryOf(a.Root), B: entryOf(b.Root)}
	var diffs []PathDiff
	type pair struct {
		a, b *Node
		path string
	}
	stack := []pair{{a.Root, b.Root, ""}}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		byName := make(map[string]*Node, len(p.b.children))
		for _, n := range p.b.children {
			byName[n.Name] = n
		}
		for _, na := range p.a.children {
			path := filepath.Join(p.path, na.Name)
			nb, ok := byName[na.Name]
			delete(byName, na.Name)
			ea := entryOf(na)
			if !ok {
				diffs = append(diffs, PathDiff{Path: path, A: ea})
				continue
			}
			eb := entryOf(nb)
			switch {
			case ea.Kind != eb.Kind:
				diffs = append(diffs, PathDiff{path, ea, eb})
			case ea.Kind == "dir":
				stack = append(stack, pair{na, nb, path})
			case ea.Size != eb.Size || ea.Alloc != eb.Alloc:
				diffs = append(diffs, PathDiff{path, ea, eb})
			}
		}
		for name, nb := range byName {
			diffs = append(diffs, PathDiff{Path: filepath.Join(p.path, name), B: entryOf(nb)})
		}
	}
	slices.SortFunc(diffs, func(x, y PathDiff) int {
		if c := cmp.Compare(y.weight(), x.weight()); c != 0 {
			return c
		}
		return cmp.Compare(x.Path, y.Path)
	})
	c.Count = len(diffs)
	if limit > 0 && len(diffs) > limit {
		diffs = diffs[:limit]
	}
	c.Diffs = diffs
	return c
}

func (d *PathDiff) weight() int64 {
	abs := func(x int64) int64 { return max(x, -x) }
	return abs(d.A.Size-d.B.Size) + abs(d.A.Alloc-d.B.Alloc)
}

func entryOf(n *Node) Entry {
	e := Entry{Size: n.Size(), Alloc: n.Alloc(), Files: n.files.Load(), Dirs: n.dirs.Load()}
	switch {
	case n.has(flagLink):
		e.Kind = "link"
	case n.has(flagMount):
		e.Kind = "mount"
	case n.has(flagCloud) && n.IsDir():
		e.Kind = "cloud"
	case n.IsDir():
		e.Kind = "dir"
	default:
		e.Kind = "file"
	}
	return e
}
