package scan

import (
	"cmp"
	"slices"
	"time"

	"diskvis/internal/patterns"
)

const (
	// StaleAfter is how long a match must be untouched to count as stale.
	StaleAfter = 180 * 24 * time.Hour
	// maxCleanupItems caps the instances listed per group; the group's
	// totals still count all of them.
	maxCleanupItems = 500
)

// entryList lets the patterns matcher read a directory listing.
type entryList []entry

func (l entryList) Len() int          { return len(l) }
func (l entryList) Name(i int) string { return l[i].name }
func (l entryList) IsDir(i int) bool  { return l[i].dir }
func (l entryList) Size(i int) int64  { return l[i].size }

// match runs the cleanup rules on the listing of it. It returns the tags
// for the entries (nil if none matched) and whether the directory's
// subtree is covered by a match, in which case nothing below it is
// matched: the outermost match wins, and skipping the lookups keeps
// node_modules and caches cheap to scan.
func (s *Scan) match(it item, entries []entry) (tags []patterns.Tag, covered bool) {
	dir := it.node
	if it.covered || dir.tag() != 0 {
		return nil, true
	}
	self, tags := s.Tree.rules.Match(it.path, entryList(entries))
	if self != 0 {
		dir.setTag(self)
		return nil, true
	}
	return tags, false
}

// CleanupItem is one match of a cleanup rule.
type CleanupItem struct {
	ID    uint32 `json:"id"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
	Alloc int64  `json:"alloc"`
	// Newest is the latest modification time in the subtree, unix seconds.
	Newest int64 `json:"newest"`
}

// CleanupGroup sums up the matches of one rule.
type CleanupGroup struct {
	Rule   patterns.Rule `json:"rule"`
	Size   int64         `json:"size"`
	Alloc  int64         `json:"alloc"`
	Count  int           `json:"count"`
	Newest int64         `json:"newest"`
	// Stale counts the matches untouched for StaleAfter, and their sizes.
	Stale      int   `json:"stale"`
	StaleSize  int64 `json:"staleSize"`
	StaleAlloc int64 `json:"staleAlloc"`
	// Items lists the largest matches, at most maxCleanupItems.
	Items []CleanupItem `json:"items"`
}

// Cleanup groups the cleanup-rule matches below id (including id itself)
// by rule. Groups and their items are sorted largest first; now decides
// which matches are stale. Inside a match, where nothing is matched again,
// it reports the enclosing match.
func (t *Tree) Cleanup(id uint32, m Mode, now time.Time) []CleanupGroup {
	r := t.rlock()
	start := t.lookup(id)
	if start == nil {
		r.unlock()
		return nil
	}
	for p := start.Parent; p != nil; p = p.Parent {
		if p.tag() != 0 {
			start = p
			break
		}
	}
	byTag := map[patterns.Tag][]CleanupItem{}
	stack := []*Node{start}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		r.visited(1)
		if tag := n.tag(); tag != 0 {
			byTag[tag] = append(byTag[tag], CleanupItem{
				ID: n.ID, IsDir: n.IsDir(), Size: n.Size(), Alloc: n.Alloc(), Newest: newest(r, n),
			})
			continue
		}
		stack = append(stack, n.children...)
	}
	r.unlock()

	staleBefore := now.Add(-StaleAfter).Unix()
	bySize := func(a, b CleanupItem) int {
		if c := cmp.Compare(b.sizeBy(m), a.sizeBy(m)); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	}
	groups := make([]CleanupGroup, 0, len(byTag))
	for tag, items := range byTag {
		rule, _ := t.rules.Rule(tag)
		g := CleanupGroup{Rule: rule, Count: len(items)}
		for _, it := range items {
			g.Size += it.Size
			g.Alloc += it.Alloc
			g.Newest = max(g.Newest, it.Newest)
			if it.Newest < staleBefore {
				g.Stale++
				g.StaleSize += it.Size
				g.StaleAlloc += it.Alloc
			}
		}
		slices.SortFunc(items, bySize)
		g.Items = items[:min(len(items), maxCleanupItems)]
		for i := range g.Items {
			g.Items[i].Path = t.Path(g.Items[i].ID)
		}
		groups = append(groups, g)
	}
	slices.SortFunc(groups, func(a, b CleanupGroup) int {
		c := cmp.Compare(b.Size, a.Size)
		if m == ModeAlloc {
			c = cmp.Compare(b.Alloc, a.Alloc)
		}
		if c != 0 {
			return c
		}
		return cmp.Compare(a.Rule.Tag, b.Rule.Tag)
	})
	return groups
}

func (it *CleanupItem) sizeBy(m Mode) int64 {
	if m == ModeAlloc {
		return it.Alloc
	}
	return it.Size
}

// newest returns the latest modification time in the subtree of n. Caller
// holds r. Directory times count too: package managers often keep the
// original times of the files they extract, so a freshly installed
// node_modules can be full of decades-old files.
func newest(r *reader, n *Node) int64 {
	latest := n.MTime
	stack := []*Node{n}
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		r.visited(len(d.children))
		for _, c := range d.children {
			latest = max(latest, c.MTime)
			if len(c.children) > 0 {
				stack = append(stack, c)
			}
		}
	}
	return latest
}
