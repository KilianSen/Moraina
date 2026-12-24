package scan

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"moraina/internal/patterns"
)

// SearchRequest is a search of the tree (see ParseQuery for the syntax).
type SearchRequest struct {
	Query string `json:"query"`
	// Scope is the folder searched; the folder itself is not a result.
	Scope uint32 `json:"scope"`
	// Mode is "size" or "alloc": what size: filters and sorting measure.
	Mode string `json:"mode"`
	// Sort is "size" (largest first, the default), "name" (A to Z),
	// "date" (newest first) or "path" (A to Z).
	Sort string `json:"sort"`
	// Reverse flips the order.
	Reverse bool `json:"reverse"`
	// Limit caps the items returned; Total still counts all matches.
	Limit int `json:"limit"`
}

// SearchItem is one match.
type SearchItem struct {
	ID    uint32       `json:"id"`
	Name  string       `json:"name"`
	Dir   string       `json:"dir"` // absolute path of the parent folder
	IsDir bool         `json:"isDir"`
	Size  int64        `json:"size"`
	Alloc int64        `json:"alloc"`
	Files int64        `json:"files"`
	MTime int64        `json:"mtime"`
	Tag   patterns.Tag `json:"tag,omitempty"`
}

// SearchResult holds the first Limit matches in order, and totals of all.
type SearchResult struct {
	Items []SearchItem `json:"items"`
	// Total counts all matches.
	Total int `json:"total"`
	// Size and Alloc add up all matches, counting a match inside another
	// match once.
	Size  int64 `json:"size"`
	Alloc int64 `json:"alloc"`
	// Terms describes the parsed query; Error is set instead if it could
	// not be parsed.
	Terms     []QueryTerm `json:"terms"`
	Error     *QueryError `json:"error,omitempty"`
	Visited   int         `json:"visited"`
	ElapsedMs float64     `json:"elapsedMs"`
	// SkippedHidden counts the hidden items (with everything inside them)
	// left out because the tree hides hidden items and the query does not
	// ask for them with is:hidden.
	SkippedHidden int `json:"skippedHidden"`
}

const (
	defaultSearchLimit = 500
	maxSearchLimit     = 20000
)

// hit is a match waiting in the top-N heap.
type hit struct {
	n    *Node
	size int64
	path string // only for sorting by path
}

// searchOrder returns the comparison for a sort: negative if a comes first.
func searchOrder(sort string, reverse bool) func(a, b hit) int {
	bySize := func(a, b hit) int { return compareRanked(ranked{a.n, a.size}, ranked{b.n, b.size}) }
	var f func(a, b hit) int
	switch sort {
	case "name":
		f = func(a, b hit) int {
			if c := compareFold(a.n.Name, b.n.Name); c != 0 {
				return c
			}
			return bySize(a, b)
		}
	case "date":
		f = func(a, b hit) int {
			if c := cmp.Compare(b.n.MTime(), a.n.MTime()); c != 0 {
				return c
			}
			return bySize(a, b)
		}
	case "path":
		f = func(a, b hit) int {
			if c := compareFold(a.path, b.path); c != 0 {
				return c
			}
			if c := strings.Compare(a.path, b.path); c != 0 {
				return c
			}
			return cmp.Compare(a.n.ID, b.n.ID)
		}
	default:
		f = bySize
	}
	if reverse {
		return func(a, b hit) int { return f(b, a) }
	}
	return f
}

// searchFrame is a directory being walked.
type searchFrame struct {
	kids    []*Node
	i       int
	pathLen int    // length of the directory's path in the path buffer
	anc     uint64 // the ancestor terms the directory satisfies
	covered bool   // the directory or one above it is a match
}

// searcher is the state of one search.
type searcher struct {
	q        *Query
	mode     Mode
	limit    int
	order    func(a, b hit) int
	reverse  bool
	byPath   bool
	needPath bool
	hide     bool // leave hidden items and what is inside them out
	h        *pqueue[hit]
	// buf holds the path below the root of the node being visited, if
	// needPath.
	buf []byte
	res SearchResult
}

func newSearcher(q *Query, req SearchRequest) *searcher {
	limit := req.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	s := &searcher{
		q:       q,
		mode:    ParseMode(req.Mode),
		limit:   min(limit, maxSearchLimit),
		order:   searchOrder(req.Sort, req.Reverse),
		reverse: req.Reverse,
		byPath:  req.Sort == "path",
		res:     SearchResult{Terms: q.Terms},
	}
	s.needPath = s.byPath || slices.ContainsFunc(q.anc, func(a ancTerm) bool { return a.self })
	s.h = newPQueue(func(a, b hit) bool { return s.order(a, b) > 0 })
	if s.res.Terms == nil {
		s.res.Terms = []QueryTerm{}
	}
	return s
}

// Search finds the nodes below req.Scope that match the query. It holds
// the read lock in short stretches, so that the scanner is not stalled, and
// stops with ctx's error when ctx is cancelled.
func (t *Tree) Search(ctx context.Context, req SearchRequest, now time.Time) (SearchResult, error) {
	started := time.Now()
	q, err := ParseQuery(req.Query, now, t.rules.Rules())
	if err != nil {
		var qe *QueryError
		if !asQueryError(err, &qe) {
			return SearchResult{}, err
		}
		return SearchResult{Error: qe, Terms: []QueryTerm{}, Items: []SearchItem{}}, nil
	}
	if len(q.anc) > 64 {
		return SearchResult{Error: &QueryError{Msg: "too many in: and path: terms"}, Terms: []QueryTerm{}, Items: []SearchItem{}}, nil
	}
	s := newSearcher(q, req)
	s.hide = t.hideHidden.Load() && !q.wantsHidden

	r := t.rlock()
	scope := t.lookup(req.Scope)
	if scope == nil {
		r.unlock()
		return SearchResult{}, ErrUnknownNode
	}
	stack := []searchFrame{s.scopeFrame(scope)}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i >= len(f.kids) {
			stack = stack[:len(stack)-1]
			continue
		}
		c := f.kids[f.i]
		f.i++
		s.res.Visited++
		if s.res.Visited&(yieldEvery-1) == 0 {
			if err := ctx.Err(); err != nil {
				r.unlock()
				return SearchResult{}, err
			}
			r.visited(yieldEvery)
		}
		if next, ok := s.visit(f, c); ok {
			stack = append(stack, next)
		}
	}
	r.unlock()

	hits := s.h.items
	slices.SortFunc(hits, s.order)
	res := s.res
	res.Items = make([]SearchItem, len(hits))
	for i, x := range hits {
		n := x.n
		res.Items[i] = SearchItem{
			ID: n.ID, Name: n.Name, Dir: t.path(n.Parent), IsDir: n.IsDir(),
			Size: n.Size(), Alloc: n.Alloc(), Files: n.files.Load(), MTime: n.MTime(), Tag: n.tag(),
		}
	}
	res.ElapsedMs = float64(time.Since(started).Microseconds()) / 1000
	return res, nil
}

// scopeFrame returns the frame that walks the children of scope, with the
// path of scope below the root and the position terms it satisfies.
func (s *searcher) scopeFrame(scope *Node) searchFrame {
	var chain []*Node
	for p := scope; p.Parent != nil; p = p.Parent {
		chain = append(chain, p)
	}
	slices.Reverse(chain)
	var anc uint64
	for _, d := range chain {
		if len(s.buf) > 0 {
			s.buf = append(s.buf, filepath.Separator)
		}
		s.buf = append(s.buf, d.Name...)
		anc = s.q.dirBits(anc, d.Name, s.buf)
	}
	return searchFrame{kids: scope.children, pathLen: len(s.buf), anc: anc}
}

// visit tests c, a child of the directory f walks, and returns the frame
// that walks c's children if they are to be walked.
func (s *searcher) visit(f *searchFrame, c *Node) (searchFrame, bool) {
	if s.hide && c.has(flagHidden) {
		// As in the views: neither it nor anything inside it is shown.
		s.res.SkippedHidden++
		return searchFrame{}, false
	}
	if s.needPath {
		s.buf = s.buf[:f.pathLen]
		if len(s.buf) > 0 {
			s.buf = append(s.buf, filepath.Separator)
		}
		s.buf = append(s.buf, c.Name...)
	}
	isDir := c.IsDir()
	bits, match, prune := s.position(f.anc)
	switch {
	case !match:
	case s.q.kind == kindFile:
		match = !isDir
	case s.q.kind == kindDir:
		match = isDir
	}
	size := c.sizeBy(s.mode)
	if match {
		for _, p := range s.q.preds {
			if p.test(c, size) == p.negated {
				match = false
				break
			}
		}
	}
	if match {
		s.add(c, size, f.covered)
	}
	if !isDir || len(c.children) == 0 || prune {
		return searchFrame{}, false
	}
	// The folder's name counts for the in: terms below it. If it is
	// excluded (-in:node_modules), so is everything below.
	bits = s.q.dirBits(bits, c.Name, nil)
	if s.q.excluded(bits) {
		return searchFrame{}, false
	}
	return searchFrame{kids: c.children, pathLen: len(s.buf), anc: bits, covered: f.covered || match}, true
}

// position evaluates the terms on the position of the node whose path is
// in s.buf, given the ones its folder satisfies: path: looks at the node
// itself, in: only at the folders above it. prune: nothing below the node
// can match either.
func (s *searcher) position(inherited uint64) (bits uint64, match, prune bool) {
	bits, match = inherited, true
	for i, a := range s.q.anc {
		if a.self && bits&(1<<i) == 0 && a.path(s.buf) {
			bits |= 1 << i
		}
		set := bits&(1<<i) != 0
		if a.negated && set {
			return bits, false, true
		}
		if !a.negated && !set {
			match = false
		}
	}
	return bits, match, false
}

// add counts a match and keeps it if it is among the first s.limit.
func (s *searcher) add(c *Node, size int64, covered bool) {
	s.res.Total++
	if !covered {
		s.res.Size += c.size.Load()
		s.res.Alloc += c.alloc.Load()
	}
	x := hit{n: c, size: size}
	switch {
	case s.h.len() < s.limit:
		if s.byPath {
			x.path = string(s.buf)
		}
		s.h.push(x)
	case s.byPath:
		// Most paths lose against the top already on the folded
		// comparison, which needs no string.
		d := compareFold(string(s.buf), s.h.top().path)
		if s.reverse {
			d = -d
		}
		if d <= 0 {
			x.path = string(s.buf)
			if s.order(x, s.h.top()) < 0 {
				s.h.replaceTop(x)
			}
		}
	case s.order(x, s.h.top()) < 0:
		s.h.replaceTop(x)
	}
}

// dirBits adds the in: terms the folder name satisfies to bits, and if
// path is not nil the path: terms the path satisfies.
func (q *Query) dirBits(bits uint64, name string, path []byte) uint64 {
	for i, a := range q.anc {
		if bits&(1<<i) != 0 {
			continue
		}
		if (!a.self && a.name(name)) || (a.self && path != nil && a.path(path)) {
			bits |= 1 << i
		}
	}
	return bits
}

// excluded reports whether bits include a negated term, which excludes
// everything below.
func (q *Query) excluded(bits uint64) bool {
	for i, a := range q.anc {
		if a.negated && bits&(1<<i) != 0 {
			return true
		}
	}
	return false
}

func asQueryError(err error, target **QueryError) bool {
	qe, ok := err.(*QueryError) //nolint:errorlint // ParseQuery returns it unwrapped
	if ok {
		*target = qe
	}
	return ok
}

// SelectionInfo sums up selected nodes, counting a node inside another
// selected node once.
type SelectionInfo struct {
	// Count is the number of selected nodes that still exist; Top of them
	// are not inside another selected node.
	Count int   `json:"count"`
	Top   int   `json:"top"`
	Size  int64 `json:"size"`
	Alloc int64 `json:"alloc"`
	Files int64 `json:"files"`
	Dirs  int64 `json:"dirs"`
	// TopIDs lists the Top nodes in the order given.
	TopIDs []uint32 `json:"topIds"`
}

// Summarize adds up the nodes with the given IDs. Unknown and removed IDs
// are left out.
func (t *Tree) Summarize(ids []uint32) SelectionInfo {
	t.mu.RLock()
	defer t.mu.RUnlock()
	set := make(map[uint32]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	out := SelectionInfo{TopIDs: []uint32{}}
	seen := make(map[uint32]bool, len(ids))
	for _, id := range ids {
		n := t.lookup(id)
		if n == nil || seen[id] {
			continue
		}
		seen[id] = true
		out.Count++
		inside := false
		for p := n.Parent; p != nil; p = p.Parent {
			if set[p.ID] && t.lookup(p.ID) != nil {
				inside = true
				break
			}
		}
		if inside {
			continue
		}
		out.Top++
		out.TopIDs = append(out.TopIDs, id)
		out.Size += n.size.Load()
		out.Alloc += n.alloc.Load()
		f, d := n.counts()
		out.Files += f
		out.Dirs += d
	}
	return out
}
