package scan

import "time"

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
// move to the trash while the folder itself stays. Of a folder matched by
// a rule with OlderThanDays (the temp folder), only the children untouched
// for that long are included: nothing in their subtree changed since. ok
// is false if an ID is unknown or was removed.
func (t *Tree) Contents(ids []uint32) (out []uint32, ok bool) {
	return t.ContentsAt(ids, time.Now())
}

// ContentsAt is Contents with now deciding which entries are old enough.
func (t *Tree) ContentsAt(ids []uint32, now time.Time) (out []uint32, ok bool) {
	r := t.rlock()
	defer r.unlock()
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
		var before int64 // entries changed at or after this are kept; 0 keeps none
		if rule, ok := t.rules.Rule(n.tag()); ok && rule.OlderThanDays > 0 {
			before = now.Add(-time.Duration(rule.OlderThanDays) * 24 * time.Hour).Unix()
		}
		for _, c := range n.children {
			if c.has(flagRemoved) || (before != 0 && newest(r, c) >= before) {
				continue
			}
			add(c.ID)
		}
	}
	return out, true
}
