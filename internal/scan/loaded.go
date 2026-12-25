package scan

import (
	"context"
	"time"
)

// Origin tells where a scan read back from a snapshot comes from.
type Origin struct {
	// File is the snapshot file it was read from.
	File string `json:"file"`
	// TakenAt is when the scan was made, in unix milliseconds.
	TakenAt int64  `json:"takenAt"`
	Host    string `json:"host"`
	OS      string `json:"os"`
	// Remote: made on another computer (or the host is unknown). Its paths
	// do not name files on this one, so file actions other than copying
	// the path are refused.
	Remote bool `json:"remote"`
	// InstallID is the installation that made the scan, "" if unknown
	// (snapshot.Meta.InstallID).
	InstallID string `json:"-"`
	// Volume identifies the volume the root was on when it was scanned
	// (fileops.VolumeID), "" if unknown.
	Volume string `json:"-"`
	// LinksUnknown: saved by an older version (snapshot format before
	// 1.2, or a JSON report), which did not flag a file's further hard
	// links, and the tree has files that may be such links (see
	// Tree.MayHideLinks). Their copies may be counted as reclaimable.
	LinksUnknown bool `json:"linksUnknown,omitempty"`
}

// linkSuspectMin is the size from which a file that allocates nothing may
// be a further hard link: smaller ones are commonly stored in their
// metadata (NTFS resident files, ext4 inline data).
const linkSuspectMin = 4096

// MayHideLinks reports whether the tree has a file that allocates nothing
// though it is larger than its metadata could hold, and is not known as a
// further hard link: in a tree read from a file that did not flag those
// links, it may be one. (It may also be compressed, sparse or a
// CompactOS file.)
func (t *Tree) MayHideLinks() bool {
	r := t.rlock()
	defer r.unlock()
	stack := []*Node{t.Root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range n.children {
			f := c.flags.Load()
			switch {
			case f&flagDir != 0:
				stack = append(stack, c)
			case f&(flagLinked|flagCloud|flagLink) == 0 && c.alloc.Load() == 0 && c.size.Load() >= linkSuspectMin:
				return true
			}
		}
		r.visited(len(n.children) + 1)
	}
	return false
}

// Loaded wraps a tree read back from a snapshot as a finished scan, so that
// every query works on it as on a live one. p holds the totals the snapshot
// recorded; denied the folders that could not be read.
func Loaded(t *Tree, generation int, p Progress, denied []string, origin *Origin) *Scan {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Scan{
		Tree:        t,
		Generation:  generation,
		ctx:         ctx,
		cancel:      cancel,
		q:           newQueue(item{}),
		start:       time.Now(),
		done:        make(chan struct{}),
		idle:        make(chan struct{}),
		deniedPaths: append([]string(nil), denied[:min(len(denied), maxDeniedPaths)]...),
		origin:      origin,
	}
	s.q.close()
	s.files.Store(p.Files)
	s.dirs.Store(p.Dirs)
	s.bytes.Store(p.Bytes)
	s.alloc.Store(p.Alloc)
	s.errs.Store(p.Errors)
	s.denied.Store(p.Denied)
	s.stopOnce.Do(func() {
		s.cancelled = p.Cancelled
		s.elapsed.Store(p.ElapsedMs)
		close(s.done)
	})
	close(s.idle)
	return s
}

// Origin returns where the scan was read from, or nil for a live scan.
func (s *Scan) Origin() *Origin { return s.origin }

// StartedAt returns when the scan started.
func (s *Scan) StartedAt() time.Time { return s.start }
