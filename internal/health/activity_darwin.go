package health

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// diskActivity is the disks' last I/O counters; activitySleep waits
// between two samples.
var (
	diskActivity  activity
	activitySleep = time.Sleep
)

// ioregTimeout bounds one ioreg call.
const ioregTimeout = 3 * time.Second

// ioregArgs list each IOBlockStorageDriver with its child IOMedia as an
// XML property list (see ioreg.go).
var ioregArgs = []string{"-r", "-c", "IOBlockStorageDriver", "-d", "2", "-w0", "-a"}

var errNoStatistics = errors.New("ioreg lists no I/O statistics for the disk")

// ioregStatistics reads every whole disk's I/O counters from the IORegistry
// (see ioreg.go): kernel counters, nothing reaches a drive.
func ioregStatistics() (map[string]ioCounters, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ioregTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", ioregArgs...).Output()
	if err != nil {
		return nil, err
	}
	return parseIoregStatistics(out, time.Now())
}

// macDiskAwake reports whether dev (/dev/disk2) is known to be awake from
// its I/O counters (see activity). False when they cannot be read: an APFS
// container's synthesized disk, for one, has no IOBlockStorageDriver of
// its own.
func macDiskAwake(dev Device) bool {
	name := strings.TrimPrefix(dev.Path, "/dev/")
	name = strings.TrimPrefix(name, "r") // /dev/rdisk2
	return diskActivity.awake(name, func() (ioCounters, error) {
		m, err := ioregStatistics()
		if err != nil {
			return ioCounters{}, err
		}
		c, ok := m[name]
		if !ok {
			return ioCounters{}, errNoStatistics
		}
		return c, nil
	}, activitySleep)
}
