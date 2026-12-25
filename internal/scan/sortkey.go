package scan

import (
	"cmp"
	"slices"
)

// SortKey is what the tree orders the children of a folder by (RowsBy).
type SortKey int

// The sort keys. Each orders largest first; ties go by size, then name.
const (
	// SortSize orders by the size in the query's mode (the default).
	SortSize SortKey = iota
	// SortDirs orders folders by how many folders their subtree holds.
	SortDirs
	// SortAvgSize orders folders by the average size of their files.
	SortAvgSize
	// SortSaved orders by the space saved on disk: logical size minus
	// allocated size (compression, sparse files, hard links counted
	// elsewhere), see Saved.
	SortSaved
)

// ParseSortKey parses a sort key as the frontend names it ("dirs",
// "avgSize", "saved"); anything else is SortSize.
func ParseSortKey(s string) SortKey {
	switch s {
	case "dirs":
		return SortDirs
	case "avgSize":
		return SortAvgSize
	case "saved":
		return SortSaved
	default:
		return SortSize
	}
}

// Saved returns how much less n allocates on disk than its logical size,
// or 0: what compression (NTFS, APFS, Btrfs), sparse files and, for a
// folder, hard links counted elsewhere save. A link, a cloud placeholder
// and a further hard link of a file allocate nothing of their own, which
// saves nothing; for a folder it is the net of its subtree, so slack in
// partly used clusters counts against it.
func Saved(size, alloc int64, isDir, link, cloud, linked bool) int64 {
	if link || (!isDir && (cloud || linked)) || alloc >= size {
		return 0
	}
	return size - alloc
}

// sortValue returns n's value for key in mode m; larger sorts first.
func sortValue(n *Node, m Mode, key SortKey) int64 {
	f := n.flags.Load()
	dir := f&flagDir != 0
	switch key {
	case SortDirs:
		if dir {
			return n.dirs.Load()
		}
		return -1
	case SortAvgSize:
		if files := n.files.Load(); dir && files > 0 {
			return n.sizeBy(m) / files
		}
		return -1
	case SortSaved:
		return Saved(n.size.Load(), n.alloc.Load(), dir, f&(flagLink|flagFollowed) != 0, f&flagCloud != 0, f&flagLinked != 0)
	default:
		return n.sizeBy(m)
	}
}

// topChildrenBy is topChildren ordered by key instead of size: the k
// children of n with the largest values, and the totals of the others.
// Unlike topChildren it sorts all of them, which is fine for a sort the
// user asked for.
func topChildrenBy(r *reader, n *Node, m Mode, key SortKey, k int, keep func(ranked) bool) ([]ranked, totals) {
	kids := n.children
	r.visited(len(kids))
	type keyed struct {
		ranked
		v int64
	}
	all := make([]keyed, 0, len(kids))
	for _, c := range kids {
		if x := (ranked{c, c.sizeBy(m)}); keep == nil || keep(x) {
			all = append(all, keyed{x, sortValue(c, m, key)})
		}
	}
	slices.SortFunc(all, func(a, b keyed) int {
		if c := cmp.Compare(b.v, a.v); c != 0 {
			return c
		}
		return compareRanked(a.ranked, b.ranked)
	})
	var rest totals
	top := make([]ranked, 0, min(max(k, 0), len(all)))
	for i, x := range all {
		if i < k {
			top = append(top, x.ranked)
		} else {
			rest.add(x.n, x.size)
		}
	}
	return top, rest
}
