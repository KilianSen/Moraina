package health

import (
	"encoding/binary"
	"errors"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// Unelevated, Windows cannot tell whether a hard disk is in standby by its
// own timer (APM, EPC): GetDevicePowerState still says D0, and the only
// question the drive answers without spinning up, CHECK POWER MODE, needs
// a read/write handle. The queries that reach the drive (temperature,
// Device Statistics, IDENTIFY) could wake it. So a hard disk is read
// unelevated only when it is known to be awake: its read or write counts
// (IOCTL_DISK_PERFORMANCE, kept by the partition manager and answered
// without reaching the drive) moved within the last activeWindow. A disk
// that is spinning but idle then shows its last known figures; one that
// is in use is read.

const (
	// ioctlDiskPerformance asks the partition manager for the disk's I/O
	// counters (FILE_ANY_ACCESS: works with the no-access handle).
	ioctlDiskPerformance = 0x00070020
	// diskPerformanceSize is sizeof(DISK_PERFORMANCE).
	diskPerformanceSize = 88

	// activeWindow is how recent a change of the counters must be for the
	// disk to count as awake: well below the shortest standby timers
	// drives ship with.
	activeWindow = 90 * time.Second
	// activityProbe is how long a disk with no recent sample is watched
	// for I/O before it is given up on.
	activityProbe = 1500 * time.Millisecond
)

// ioCounters are a disk's cumulative I/O counts and bytes at one moment.
type ioCounters struct {
	at                   time.Time
	reads, writes        uint32
	bytesRead, bytesWrit int64
}

// moved reports whether any I/O happened between a and b.
func (a ioCounters) moved(b ioCounters) bool {
	return a.reads != b.reads || a.writes != b.writes || a.bytesRead != b.bytesRead || a.bytesWrit != b.bytesWrit
}

// parseDiskPerformance reads a DISK_PERFORMANCE: BytesRead, BytesWritten,
// ReadTime, WriteTime, IdleTime (LARGE_INTEGER), ReadCount, WriteCount
// (ULONG), ...
func parseDiskPerformance(b []byte, at time.Time) (ioCounters, error) {
	if len(b) < 48 {
		return ioCounters{}, errors.New("short disk performance data")
	}
	return ioCounters{
		at:        at,
		bytesRead: int64(binary.LittleEndian.Uint64(b[0:])),
		bytesWrit: int64(binary.LittleEndian.Uint64(b[8:])),
		reads:     binary.LittleEndian.Uint32(b[40:]),
		writes:    binary.LittleEndian.Uint32(b[44:]),
	}, nil
}

// activity remembers each disk's last I/O counters, to tell from two
// samples whether it was in use.
type activity struct {
	mu   sync.Mutex
	last map[string]ioCounters
}

var diskActivity activity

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

// diskCounters reads the disk's I/O counters through hd (any access).
func diskCounters(hd windows.Handle) (ioCounters, error) {
	b, err := ioctl(hd, ioctlDiskPerformance, nil, diskPerformanceSize)
	if err != nil {
		return ioCounters{}, err
	}
	return parseDiskPerformance(b, time.Now())
}
