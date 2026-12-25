package scan

import "sync"

// Hard links: a file with several names in the tree is counted once. Its
// allocation sits on one of its nodes, the carrier; the others are marked
// flagLinked and allocate nothing. hardLinks remembers, per file with
// several links, the carrier and one other link known in the tree (the
// spare), so that when the carrier leaves the tree (deleted, trashed
// through the app, replaced) while the data stays on disk under another
// name, the allocation moves to the spare instead of being lost. A spare
// is found again when a folder holding another link is listed again.
//
// Only files with more than one link are kept, and per file two pointers:
// a tree of backups made of hard links (rsnapshot, Time Machine-like
// tools) costs about one map entry per file, not one per link.

// linkKey identifies a file with several links: (device, inode) on Unix;
// (0, file ID with its sequence number) on Windows.
type linkKey [2]uint64

type linkGroup struct {
	key     linkKey
	carrier *Node // counts the data; nil once it left the tree with no spare known
	spare   *Node // another link in the tree, if one is known
}

type hardLinks struct {
	mu       sync.Mutex
	byKey    map[linkKey]*linkGroup
	carriers map[*Node]*linkGroup

	// During a live refresh on Unix (collect set), the files whose links
	// the refresh may have miscounted: see probe.go.
	collect bool
	fresh   []*linkGroup // started by a new link counted in full, no other link known
	orphans []orphan     // the carrier left, and no other link was known to take over
}

// orphan is a file whose carrier left the tree with no spare known.
type orphan struct {
	g           *linkGroup
	size, alloc int64
}

// alive reports whether n is still in the tree: neither it nor a folder
// above it was removed. It reads only flags, so it holds for nodes that
// have no ID yet.
func alive(n *Node) bool {
	for p := n; p != nil; p = p.Parent {
		if p.has(flagRemoved) {
			return false
		}
	}
	return true
}

// see records the node n as a link of the file key and reports whether n
// carries its data: it is the first link seen, or the carrier left the
// tree and no other link took over. hint, if not nil, is a node of the
// tree known to be another link of the file whose data is counted (found
// by the file's other names), for a file not seen as linked before.
func (h *hardLinks) see(key linkKey, n, hint *Node) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.byKey == nil {
		h.byKey = map[linkKey]*linkGroup{}
		h.carriers = map[*Node]*linkGroup{}
	}
	g := h.byKey[key]
	if g == nil {
		g = &linkGroup{key: key}
		h.byKey[key] = g
		if hint != nil && hint != n && alive(hint) {
			g.carrier = hint
			h.carriers[hint] = g
		} else if h.collect {
			h.fresh = append(h.fresh, g)
		}
	}
	if g.carrier == nil || !alive(g.carrier) {
		if g.carrier != nil {
			delete(h.carriers, g.carrier)
		}
		g.carrier = n
		h.carriers[n] = g
		return true
	}
	if g.carrier != n {
		g.spare = n
	}
	return g.carrier == n
}

// add registers the carrier and another link of the file key found by a
// scan that tells links apart only once it has seen them all (Windows).
func (h *hardLinks) add(key linkKey, carrier, link *Node) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.byKey == nil {
		h.byKey = map[linkKey]*linkGroup{}
		h.carriers = map[*Node]*linkGroup{}
	}
	g := h.byKey[key]
	if g == nil {
		g = &linkGroup{key: key, carrier: carrier}
		h.byKey[key] = g
		h.carriers[carrier] = g
	}
	if link != g.carrier {
		g.spare = link
	}
}

// relisted is told that the file key, listed again, has the node n, a
// further link allocating nothing: if its carrier left the tree, n takes
// over (and reports true); else n becomes the spare if none is known.
func (h *hardLinks) relisted(key linkKey, n *Node) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.byKey[key]
	switch {
	case g == nil:
		return false
	case g.carrier == nil || !alive(g.carrier):
		if g.carrier != nil {
			delete(h.carriers, g.carrier)
		}
		g.carrier = n
		h.carriers[n] = g
		return true
	case g.spare == nil || !alive(g.spare):
		g.spare = n
	}
	return false
}

// drop is told that the file node n leaves the tree. If n carried the data
// of a file with another link in the tree, the spare takes over: it gets
// n's allocation, which is added to the folders above it, and drop
// returns it. Caller holds the tree's write lock.
func (h *hardLinks) drop(n *Node) *Node {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.carriers[n]
	if g == nil {
		return nil
	}
	delete(h.carriers, n)
	sv := g.spare
	g.carrier, g.spare = nil, nil
	if sv == nil || sv == n || !alive(sv) {
		if h.collect && n.alloc.Load() > 0 {
			h.orphans = append(h.orphans, orphan{g, n.size.Load(), n.alloc.Load()})
		}
		return nil
	}
	g.carrier = sv
	h.carriers[sv] = g
	a := n.alloc.Load()
	sv.flags.And(^flagLinked)
	sv.alloc.Add(a)
	for p := sv.Parent; p != nil; p = p.Parent {
		p.alloc.Add(a)
	}
	return sv
}

// discard is told that the node n was never added to the tree (its
// folder's listing was dropped): a file whose carrier it was has none.
func (h *hardLinks) discard(n *Node) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if g := h.carriers[n]; g != nil {
		delete(h.carriers, n)
		g.carrier = nil
	}
}

// forgotten is told that the node n left the tree (Tree.forget): a followed
// link gives up its target, and a file that carried the data of hard links
// hands it to another link, which it returns. Caller holds the tree's
// write lock.
func (s *Scan) forgotten(n *Node) *Node {
	f := n.flags.Load()
	if f&flagFollowed != 0 {
		s.release(n)
	}
	if f&flagErr != 0 {
		s.readable(n, s.Tree.path(n))
	}
	if f&flagDir == 0 {
		return s.hard.drop(n)
	}
	return nil
}
