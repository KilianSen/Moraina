package scan

// SortedChildren returns the children of the node with the given ID, largest
// first in mode m, or nil if the ID is unknown. Unlike Rows it does not need
// an expansion state, which suits callers that walk the tree themselves
// (the command-line report).
func (t *Tree) SortedChildren(id uint32, m Mode) []Item {
	r := t.rlock()
	defer r.unlock()
	n := t.lookup(id)
	if n == nil {
		return nil
	}
	return t.sortedChildren(r, n, m)
}

// Contents returns the IDs of the children of each directory in ids, and
// the IDs of the other (file) nodes themselves, in order and without
// duplicates. It is how "empty this folder" becomes a list of things to
// move to the trash while the folder itself stays. ok is false if an ID is
// unknown or was removed.
func (t *Tree) Contents(ids []uint32) (out []uint32, ok bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	seen := make(map[uint32]struct{}, len(ids))
	add := func(id uint32) {
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	for _, id := range ids {
		n := t.lookup(id)
		if n == nil {
			return nil, false
		}
		if !n.IsDir() {
			add(id)
			continue
		}
		for _, c := range n.children {
			if !c.has(flagRemoved) {
				add(c.ID)
			}
		}
	}
	return out, true
}
