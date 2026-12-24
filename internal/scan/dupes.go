package scan

import (
	"cmp"
	"slices"
)

// DupFile is a file that may have duplicates: another file below the same
// folder has the same size. internal/dupes reads them to compare contents.
type DupFile struct {
	ID    uint32
	Path  string
	Size  int64
	Alloc int64
	MTime int64 // unix seconds, as scanned
}

// DupCandidates returns the files below id that share their size with at
// least one other of them, largest first: the only files that can have a
// duplicate. Left out are files smaller than minSize (and empty ones),
// links, cloud placeholders (reading one would download it) and, when the
// tree hides hidden items, hidden files and folders. nil if id is unknown.
func (t *Tree) DupCandidates(id uint32, minSize int64) []DupFile {
	minSize = max(minSize, 1)
	r := t.rlock()
	n := t.lookup(id)
	if n == nil {
		r.unlock()
		return nil
	}
	var files []*Node
	bySize := map[int64]int{}
	walkFiles(r, n, t.hideHidden.Load(), func(f *Node) {
		if f.has(flagCloud|flagRemoved) || f.Size() < minSize {
			return
		}
		files = append(files, f)
		bySize[f.Size()]++
	})
	r.unlock()

	files = slices.DeleteFunc(files, func(f *Node) bool { return bySize[f.Size()] < 2 })
	slices.SortFunc(files, func(a, b *Node) int {
		if a.Size() != b.Size() {
			return cmp.Compare(b.Size(), a.Size())
		}
		return cmp.Compare(a.ID, b.ID)
	})
	out := make([]DupFile, len(files))
	for i, f := range files {
		out[i] = DupFile{ID: f.ID, Path: t.path(f), Size: f.Size(), Alloc: f.Alloc(), MTime: f.MTime()}
	}
	return out
}

// Exists reports whether the node with the given ID is still in the tree
// (it, nor any folder it is in, was moved to the trash).
func (t *Tree) Exists(id uint32) bool { return t.Get(id) != nil }
