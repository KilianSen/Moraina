package scan

// Hard links a live refresh would miscount on Unix.
//
// The scan keeps only files with more than one link in hardLinks; a Unix
// listing tells a file's link count but not its other names. So a refresh
// could not tell two cases:
//
//   - A new hard link (cp -al, rsnapshot) to a file that had one name at
//     the scan: the new name starts a group of its own and is counted in
//     full, and the file's old name is counted too. Its folder is not
//     listed again: inotify reports a link count change only to a watch on
//     the file itself, not to its folder's.
//   - The link carrying a file's allocation deleted while no other link of
//     it was known (the spare): its allocation left the tree although
//     another link in the tree still holds the data.
//
// After the refresh, probeLinks looks for those other names: files of the
// same size in the tree (counted in full for the first case, further
// links allocating nothing for the second) are asked for their device and
// inode, at most maxLinkProbes per refresh, and a match is counted as the
// file's other link. Windows asks a file for its other names instead (see
// refreshLinks).

// maxLinkProbes caps the files probeLinks asks per refresh.
var maxLinkProbes = 1 << 14

// probeWant is a file probeLinks looks for another link of.
type probeWant struct {
	g      *linkGroup
	orphan *orphan // nil for a group a new link started
}

// probeLinks fixes the counts of the files the refresh may have
// miscounted (hardLinks.fresh and orphans). Caller holds s.refresh.mu.
func (r *refresher) probeLinks(fresh []*linkGroup, orphans []orphan) {
	s, t, h := r.s, r.s.Tree, &r.s.hard
	wants, newSizes, oldSizes := probeWants(h, fresh, orphans)
	if len(wants) == 0 {
		return
	}
	for _, c := range t.probeCandidates(newSizes, oldSizes) {
		if s.ctx.Err() != nil || len(wants) == 0 {
			return
		}
		key, ok := fileKey(t.path(c))
		if !ok {
			continue
		}
		w, ok := wants[key]
		if !ok {
			continue
		}
		t.lockW()
		h.mu.Lock()
		var done bool
		if w.orphan != nil {
			done = r.adopt(w.g, c, w.orphan.alloc)
		} else {
			done = r.join(w.g, c)
		}
		h.mu.Unlock()
		t.unlockW()
		if done {
			delete(wants, key)
		}
	}
}

// probeWants returns the files to look for other links of, by key, and
// the sizes to look at: of new groups' files (newSizes) and of orphans
// (oldSizes).
func probeWants(h *hardLinks, fresh []*linkGroup, orphans []orphan) (wants map[linkKey]probeWant, newSizes, oldSizes map[int64]bool) {
	wants, newSizes, oldSizes = map[linkKey]probeWant{}, map[int64]bool{}, map[int64]bool{}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, g := range fresh {
		if c := g.carrier; c != nil && g.spare == nil && alive(c) && c.alloc.Load() > 0 {
			newSizes[c.size.Load()] = true
			wants[g.key] = probeWant{g: g}
		}
	}
	for i := range orphans {
		if o := &orphans[i]; o.g.carrier == nil {
			oldSizes[o.size] = true
			wants[o.g.key] = probeWant{g: o.g, orphan: o}
		}
	}
	return wants, newSizes, oldSizes
}

// probeCandidates returns the files of the tree that may be another link
// of a file looked for, at most maxLinkProbes: of a size in newSizes and
// counted in full, or of a size in oldSizes and a further link.
func (t *Tree) probeCandidates(newSizes, oldSizes map[int64]bool) []*Node {
	var cands []*Node
	rd := t.rlock()
	defer rd.unlock()
	stack := []*Node{t.Root}
	for len(stack) > 0 && len(cands) < maxLinkProbes {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range n.children {
			f := c.flags.Load()
			switch {
			case f&flagRemoved != 0:
			case f&flagDir != 0:
				if f&(flagLink|flagMount|flagExcluded|flagCloud|flagMeta) == 0 {
					stack = append(stack, c)
				}
			case f&(flagLink|flagCloud) != 0:
			case f&flagLinked != 0:
				if oldSizes[c.size.Load()] {
					cands = append(cands, c)
				}
			case newSizes[c.size.Load()] && c.alloc.Load() > 0:
				cands = append(cands, c)
			}
		}
		rd.visited(len(n.children) + 1)
	}
	return cands
}

// join makes old, a file counted in full that was there before, the
// carrier of the group g, which a new link started: the new link, counted
// in full too, becomes a further link allocating nothing. Caller holds
// the tree's write lock and h.mu.
func (r *refresher) join(g *linkGroup, old *Node) bool {
	h := &r.s.hard
	nw := g.carrier
	if nw == nil || nw == old || g.spare != nil || !alive(nw) || !alive(old) || old.has(flagLinked) || h.carriers[old] != nil {
		return false
	}
	a := nw.alloc.Load()
	nw.alloc.Store(0)
	nw.setFlag(flagLinked)
	for p := nw.Parent; p != nil; p = p.Parent {
		p.alloc.Add(-a)
	}
	delete(h.carriers, nw)
	g.carrier, g.spare = old, nw
	h.carriers[old] = g
	r.mark(nw)
	return true
}

// adopt makes link, a further link allocating nothing, the carrier of the
// group g, whose carrier left the tree with alloc: the data is still on
// disk. Caller holds the tree's write lock and h.mu.
func (r *refresher) adopt(g *linkGroup, link *Node, alloc int64) bool {
	h := &r.s.hard
	if g.carrier != nil || !alive(link) || !link.has(flagLinked) || link.alloc.Load() != 0 {
		return false
	}
	link.flags.And(^flagLinked)
	link.alloc.Store(alloc)
	for p := link.Parent; p != nil; p = p.Parent {
		p.alloc.Add(alloc)
	}
	g.carrier = link
	h.carriers[link] = g
	r.mark(link)
	return true
}

// startProbe makes the hard links collect what a refresh may miscount,
// where probeLinks can fix it (Unix).
func (h *hardLinks) startProbe() {
	if !probesLinks {
		return
	}
	h.mu.Lock()
	h.collect, h.fresh, h.orphans = true, nil, nil
	h.mu.Unlock()
}

// endProbe stops collecting and returns what was collected.
func (h *hardLinks) endProbe() ([]*linkGroup, []orphan) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fresh, orphans := h.fresh, h.orphans
	h.collect, h.fresh, h.orphans = false, nil, nil
	return fresh, orphans
}
