package scan

import "errors"

var (
	// ErrScanning is returned by Remove while the scan is still running:
	// workers may still attach children to the node or add to its totals.
	ErrScanning = errors.New("the scan is still running")
	// ErrUnknownNode is returned for an ID that does not exist or whose node
	// was already removed.
	ErrUnknownNode = errors.New("unknown node")
	// ErrRemoveRoot is returned when asked to remove the scan root.
	ErrRemoveRoot = errors.New("the scan root cannot be removed")
)

// Remove detaches the node with the given ID from the tree, after it was
// deleted or moved to the trash, and subtracts it from its ancestors'
// totals. Its ID (and those of its descendants) is rejected by queries
// afterwards. Only allowed once the scan has finished.
func (s *Scan) Remove(id uint32) error {
	select {
	case <-s.done:
	default:
		return ErrScanning
	}
	return s.Tree.remove(id)
}

func (t *Tree) remove(id uint32) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := t.lookup(id)
	switch {
	case n == nil:
		return ErrUnknownNode
	case n.Parent == nil:
		return ErrRemoveRoot
	}

	// Readers may hold the old children slice, so build a new one.
	old := n.Parent.children
	kids := make([]*Node, 0, len(old)-1)
	for _, c := range old {
		if c != n {
			kids = append(kids, c)
		}
	}
	n.Parent.children = kids
	n.setFlag(flagRemoved)

	// Undo what the scanner added for n: a file counts as one file, a
	// directory it descended into as one directory plus its subtree. Links
	// and mount points were never counted.
	size, alloc := n.size.Load(), n.alloc.Load()
	var files, dirs int64
	switch {
	case n.has(flagLink), n.has(flagMount):
	case n.IsDir():
		files, dirs = n.files.Load(), n.dirs.Load()+1
	default:
		files = 1
	}
	for p := n.Parent; p != nil; p = p.Parent {
		p.size.Add(-size)
		p.alloc.Add(-alloc)
		p.files.Add(-files)
		p.dirs.Add(-dirs)
	}
	return nil
}
