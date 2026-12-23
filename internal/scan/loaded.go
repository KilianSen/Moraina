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
