package health

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A hard disk whose power mode cannot be read is asked nothing that could
// spin it up unless it is known to be awake: its I/O counters, which the
// OS keeps and answers without reaching the drive, moved within the last
// activeWindow (Windows: IOCTL_DISK_PERFORMANCE, see activity_windows.go;
// Linux: /sys/block/<dev>/stat, see activity_linux.go; macOS: the
// IOBlockStorageDriver's Statistics, see ioreg.go).

const (
	// activeWindow is how recent a change of the counters must be for the
	// disk to count as awake: well below the shortest standby timers
	// drives ship with.
	activeWindow = 90 * time.Second
	// activityProbe is how long a disk with no recent sample is watched
	// for I/O before it is given up on.
	activityProbe = 1500 * time.Millisecond
)

// ioCounters are a disk's cumulative I/O counts and bytes at one moment,
// and the requests under way then (Linux only).
type ioCounters struct {
	at                   time.Time
	reads, writes        uint32
	bytesRead, bytesWrit int64
	inFlight             uint32
}

// moved reports whether any I/O happened between a and b, or was under way
// at b.
func (a ioCounters) moved(b ioCounters) bool {
	return a.reads != b.reads || a.writes != b.writes || a.bytesRead != b.bytesRead || a.bytesWrit != b.bytesWrit || b.inFlight > 0
}

// parseBlockStat reads /sys/block/<dev>/stat: reads completed, reads
// merged, sectors read, ms reading, writes completed, writes merged,
// sectors written, ms writing, requests in flight, ... The kernel counts
// only the I/O of file systems and programs, not pass-through commands
// (CHECK POWER MODE, SMART), so asking the drive does not count as use.
func parseBlockStat(s string, at time.Time) (ioCounters, error) {
	f := strings.Fields(s)
	if len(f) < 9 {
		return ioCounters{}, errors.New("short block device stat")
	}
	var v [9]uint64
	for i := range v {
		n, err := strconv.ParseUint(f[i], 10, 64)
		if err != nil {
			return ioCounters{}, err
		}
		v[i] = n
	}
	return ioCounters{
		at:        at,
		reads:     uint32(v[0]),
		writes:    uint32(v[4]),
		bytesRead: int64(v[2]),
		bytesWrit: int64(v[6]),
		inFlight:  uint32(v[8]),
	}, nil
}

// activity remembers each disk's last I/O counters, to tell from two
// samples whether it was in use.
type activity struct {
	mu   sync.Mutex
	last map[string]ioCounters
}

// seen records cur for the disk and reports whether the counters moved
// since the previous sample, if that was taken within activeWindow.
func (a *activity) seen(key string, cur ioCounters) bool {
	key = strings.ToLower(key)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.last == nil {
		a.last = map[string]ioCounters{}
	}
	prev, ok := a.last[key]
	a.last[key] = cur
	if cur.inFlight > 0 {
		return true
	}
	return ok && cur.at.Sub(prev.at) <= activeWindow && cur.at.After(prev.at) && prev.moved(cur)
}

// awake reports whether the disk is known to be awake: its I/O counters
// moved since a sample within activeWindow, or while it is watched for
// probe now. sample reads the counters; sleep waits. False when the
// counters cannot be read.
func (a *activity) awake(key string, sample func() (ioCounters, error), sleep func(time.Duration)) bool {
	cur, err := sample()
	if err != nil {
		return false
	}
	if a.seen(key, cur) {
		return true
	}
	sleep(activityProbe)
	next, err := sample()
	if err != nil {
		return false
	}
	return a.seen(key, next)
}
