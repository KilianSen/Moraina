package scan

import (
	"slices"
	"time"
)

// Age analysis: how much of a folder was last modified when. Only the
// modification time is used. The scanner does not record the last-access
// time: NTFS often does not update it (and Windows disables it by default
// on large volumes), Linux mounts use relatime, and reading it would cost
// the scan for a number that cannot be trusted.

// AgeBucket sums up the files last modified in one span of time.
type AgeBucket struct {
	// Key names the bucket: "1mo", "6mo", "1y", "2y", "5y", "old" or
	// "unknown".
	Key   string `json:"key"`
	Label string `json:"label"`
	// From and To bound the modification times in the bucket, unix
	// seconds: From <= mtime < To. 0 leaves that end open. Both are 0 for
	// the unknown bucket (files without a modification time).
	From int64 `json:"from"`
	To   int64 `json:"to"`
	// Query is the search (see ParseQuery) that lists the bucket's files,
	// or "" if there is none (unknown times match no time filter).
	Query string `json:"query"`
	Size  int64  `json:"size"`
	Alloc int64  `json:"alloc"`
	Files int64  `json:"files"`
}

// AgeFolder is a folder nothing in which was modified for a long time.
type AgeFolder struct {
	ID    uint32 `json:"id"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Alloc int64  `json:"alloc"`
	Files int64  `json:"files"`
	// Newest is the latest modification time in the folder (its own
	// included, as Cleanup counts it), unix seconds.
	Newest int64 `json:"newest"`
}

// AgeReport is the age analysis of a folder.
type AgeReport struct {
	// Buckets go from the newest to the oldest, then unknown; all of them
	// are always present.
	Buckets []AgeBucket `json:"buckets"`
	// Oldest lists the largest folders whose newest file is older than
	// StaleAfter, outermost only (a stale folder inside a stale folder is
	// part of it), largest first, at most maxAgeFolders.
	Oldest []AgeFolder `json:"oldest"`
	// StaleBefore is the time a folder's newest file must be older than to
	// be listed in Oldest, unix seconds.
	StaleBefore int64 `json:"staleBefore"`
	// Now is the time the buckets were measured from, unix seconds.
	Now int64 `json:"now"`
}

// AgeOptions tune Age.
type AgeOptions struct {
	// StaleAfter is how long a folder must be untouched to be listed in
	// AgeReport.Oldest; 0 means the default, StaleAfter (as Cleanup).
	StaleAfter time.Duration
}

const maxAgeFolders = 50

// ageSpan is one bucket boundary: files at least this old go to the next
// bucket. The spans are written as search ages, so that a bucket's query
// selects exactly its files (parseAge measures them the same way).
type ageSpan struct {
	key, label string
	years      int
	months     int
}

var ageSpans = []ageSpan{
	{"1mo", "Less than 1 month", 0, 1},
	{"6mo", "1 to 6 months", 0, 6},
	{"1y", "6 to 12 months", 1, 0},
	{"2y", "1 to 2 years", 2, 0},
	{"5y", "2 to 5 years", 5, 0},
}

// ageBuckets returns the empty buckets for now, newest first.
func ageBuckets(now time.Time) []AgeBucket {
	out := make([]AgeBucket, 0, len(ageSpans)+2)
	var to int64 // the newer end of the bucket; 0: open (files in the future)
	prev := ""
	for _, s := range ageSpans {
		from := now.AddDate(-s.years, -s.months, 0).Unix()
		q := "is:file age<" + s.key
		if prev != "" {
			q = "is:file age>" + prev + " age<" + s.key
		}
		out = append(out, AgeBucket{Key: s.key, Label: s.label, From: from, To: to, Query: q})
		to, prev = from, s.key
	}
	out = append(out,
		AgeBucket{Key: "old", Label: "More than 5 years", To: to, Query: "is:file age>" + prev},
		AgeBucket{Key: "unknown", Label: "Unknown date"},
	)
	return out
}

// bucketOf returns the index in b (from ageBuckets) of a modification time.
func bucketOf(b []AgeBucket, mtime int64) int {
	if mtime <= 0 {
		return len(b) - 1
	}
	for i := range len(b) - 2 {
		if mtime >= b[i].From {
			return i
		}
	}
	return len(b) - 2
}

// ageFrame is a directory being walked by Age.
type ageFrame struct {
	n      *Node
	i      int
	newest int64
	// mark is the length of the candidate list when the directory was
	// entered: the candidates after it are inside the directory.
	mark int
}

// Age measures the files below id by modification time, and finds the
// largest folders below it untouched since opts.StaleAfter. Hidden items
// are left out while the tree hides them, as Search leaves them out, so
// that a bucket's search finds the files it counts.
func (t *Tree) Age(id uint32, m Mode, now time.Time, opts AgeOptions) AgeReport {
	stale := opts.StaleAfter
	if stale <= 0 {
		stale = StaleAfter
	}
	staleBefore := now.Add(-stale).Unix()
	rep := AgeReport{Buckets: ageBuckets(now), Oldest: []AgeFolder{}, StaleBefore: staleBefore, Now: now.Unix()}

	r := t.rlock()
	start := t.lookup(id)
	if start == nil {
		r.unlock()
		return rep
	}
	hide := t.hideHidden.Load()
	// A post-order walk: a directory's newest time is known when it is
	// left. A stale directory replaces the stale ones found inside it.
	var cands []ranked
	stack := []ageFrame{{n: start, newest: start.MTime()}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i == 0 {
			r.visited(len(f.n.children))
		}
		if f.i < len(f.n.children) {
			c := f.n.children[f.i]
			f.i++
			switch {
			case hide && c.has(flagHidden):
			case c.IsDir():
				stack = append(stack, ageFrame{n: c, newest: c.MTime(), mark: len(cands)})
			default:
				f.newest = max(f.newest, c.MTime())
				if !c.has(flagLink) {
					b := &rep.Buckets[bucketOf(rep.Buckets, c.MTime())]
					b.Size += c.Size()
					b.Alloc += c.Alloc()
					b.Files++
				}
			}
			continue
		}
		done := *f
		stack = stack[:len(stack)-1]
		if len(stack) == 0 {
			break // the folder itself is not a candidate
		}
		parent := &stack[len(stack)-1]
		parent.newest = max(parent.newest, done.newest)
		if done.newest > 0 && done.newest < staleBefore && !done.n.has(flagLink|flagMount|flagExcluded) {
			if size := done.n.sizeBy(m); size > 0 {
				cands = append(cands[:done.mark], ranked{done.n, size})
			}
		}
	}

	slices.SortFunc(cands, compareRanked)
	cands = cands[:min(len(cands), maxAgeFolders)]
	newest := make([]int64, len(cands))
	for i, c := range cands {
		newest[i] = latest(r, c.n)
	}
	r.unlock()

	for i, c := range cands {
		rep.Oldest = append(rep.Oldest, AgeFolder{
			ID: c.n.ID, Path: t.path(c.n), Size: c.n.Size(), Alloc: c.n.Alloc(), Files: c.n.files.Load(), Newest: newest[i],
		})
	}
	return rep
}

// latest is newest, leaving out what the tree hides. Caller holds r.
func latest(r *reader, n *Node) int64 {
	if !r.t.hideHidden.Load() {
		return newest(r, n)
	}
	out := n.MTime()
	stack := []*Node{n}
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		r.visited(len(d.children))
		for _, c := range d.children {
			if c.has(flagHidden) {
				continue
			}
			out = max(out, c.MTime())
			if len(c.children) > 0 {
				stack = append(stack, c)
			}
		}
	}
	return out
}

// TreemapAges is Treemap with T set on every leaf: a file's modification
// time, or for a folder that is not expanded the newest modification time
// inside it (as Cleanup measures it), for coloring the map by age. The
// folders not expanded are disjoint, so this reads each node at most once
// more than Treemap does.
func (t *Tree) TreemapAges(id uint32, m Mode) *TMNode {
	out := t.Treemap(id, m)
	if out == nil {
		return nil
	}
	r := t.rlock()
	defer r.unlock()
	stack := []*TMNode{out}
	for len(stack) > 0 {
		tm := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(tm.C) > 0 {
			stack = append(stack, tm.C...)
			continue
		}
		if tm.Other > 0 {
			continue
		}
		n := t.lookup(tm.ID)
		switch {
		case n == nil:
		case !n.IsDir():
			tm.T = n.MTime()
		default:
			tm.T = latest(r, n)
		}
	}
	return out
}
