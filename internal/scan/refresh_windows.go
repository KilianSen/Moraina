package scan

import (
	"errors"

	"golang.org/x/sys/windows"
)

// refreshVolOf returns volume information for listing folders of the scan
// s again: the same listing class and the records counted, which tell
// new files that are hard links of data counted already apart from new
// data (see refreshLinks).
func refreshVolOf(v *volInfo, s *Scan) *volInfo {
	r := &volInfo{dedupe: v.dedupe, volRoot: v.volRoot, linkBits: v.linkBits}
	r.class.Store(v.class.Load())
	if r.dedupe {
		r.refresh = &refreshLinks{known: s.hard.known, find: s.Tree.carrierAt}
	}
	return r
}

// isNotDir reports whether err says a path is not a folder.
func isNotDir(err error) bool { return errors.Is(err, windows.ERROR_DIRECTORY) }

// linkCount returns the number of hard links of the file at path, 0 if it
// cannot be asked.
func linkCount(path string) uint32 {
	info, ok := standardInfo(path)
	if !ok {
		return 0
	}
	return info.NumberOfLinks
}

// known reports whether the file key is known as linked with a carrier
// in the tree.
func (h *hardLinks) known(key linkKey) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.byKey[key]
	return g != nil && g.carrier != nil && alive(g.carrier)
}

// carrierAt returns the file node at path if it carries data (not a
// further hard link, a cloud file or one allocating nothing), or nil.
func (t *Tree) carrierAt(path string) *Node {
	id, ok := t.Lookup(path)
	if !ok {
		return nil
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	n := t.lookup(id)
	if n == nil || n.IsDir() || n.has(flagLinked|flagLink|flagCloud) || n.alloc.Load() == 0 {
		return nil
	}
	return n
}
