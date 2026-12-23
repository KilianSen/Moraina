package scan

// SortedChildren returns the children of the node with the given ID, largest
// first in mode m, or nil if the ID is unknown. Unlike Rows it does not need
// an expansion state, which suits callers that walk the tree themselves
// (the command-line report).
func (t *Tree) SortedChildren(id uint32, m Mode) []Item {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if int(id) >= len(t.nodes) {
		return nil
	}
	return t.sortedChildren(t.nodes[id], m)
}
