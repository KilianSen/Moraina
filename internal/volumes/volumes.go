// Package volumes lists the drives and mount points a user may want to scan.
package volumes

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Volume is a drive (Windows) or mount point (macOS, Linux).
type Volume struct {
	Path    string `json:"path"`
	Label   string `json:"label"`
	FS      string `json:"fs"`
	Network bool   `json:"network"` // a network share: scans are slower and may stall
	Total   int64  `json:"total"`
	Free    int64  `json:"free"`
	// Available is false when the size query failed or did not answer in
	// time (e.g. an unreachable share); Reason then says why.
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}

// statTimeout bounds how long List waits for any one volume. A hard NFS
// mount can block statfs forever and an unreachable SMB server stalls for
// about a minute, which must not keep the drive list from appearing.
const statTimeout = 2 * time.Second

// errSkip marks a volume that is not worth listing, such as an empty card
// reader or optical drive.
var errSkip = errors.New("no medium")

// statFunc fills in the size (and possibly label) of a volume. It may block
// for as long as the OS lets it.
type statFunc func(v Volume) (Volume, error)

// querier runs stat calls with a timeout. A call that does not return is
// left running in the background, and later queries for the same path wait
// for it instead of starting another: a stuck statfs holds an OS thread, so
// opening the drive menu repeatedly must not pile them up.
type querier struct {
	stat     statFunc
	timeout  time.Duration
	mu       sync.Mutex
	inflight map[string]*statCall
}

type statCall struct {
	done chan struct{}
	v    Volume
	err  error
}

var defaultQuerier = &querier{stat: statVolume, timeout: statTimeout}

// List returns the volumes with their sizes. It returns within about two
// seconds even if some volumes do not respond; those are marked unavailable.
func List() []Volume {
	return defaultQuerier.query(candidates())
}

func (q *querier) query(vols []Volume) []Volume {
	ctx, cancel := context.WithTimeout(context.Background(), q.timeout)
	defer cancel()
	type pending struct {
		v Volume
		c *statCall
	}
	calls := make([]pending, len(vols))
	for i, v := range vols {
		calls[i] = pending{v, q.start(v)}
	}
	out := make([]Volume, 0, len(vols))
	for _, p := range calls {
		c := p.c
		select {
		case <-c.done:
		case <-ctx.Done():
		}
		// Checked again on its own: when both channels are ready, select
		// picks one at random, and a finished result should win.
		select {
		case <-c.done:
			if errors.Is(c.err, errSkip) {
				continue
			}
			v := c.v
			v.Available = c.err == nil
			if c.err != nil {
				v.Reason = c.err.Error()
			}
			out = append(out, v)
		default:
			v := p.v
			v.Reason = "not responding"
			out = append(out, v)
		}
	}
	return out
}

// start returns the running stat call for v's path, or starts one.
func (q *querier) start(v Volume) *statCall {
	q.mu.Lock()
	defer q.mu.Unlock()
	if c, ok := q.inflight[v.Path]; ok {
		return c
	}
	if q.inflight == nil {
		q.inflight = map[string]*statCall{}
	}
	c := &statCall{done: make(chan struct{})}
	q.inflight[v.Path] = c
	go func() {
		c.v, c.err = q.stat(v)
		q.mu.Lock()
		delete(q.inflight, v.Path)
		q.mu.Unlock()
		close(c.done)
	}()
	return c
}
