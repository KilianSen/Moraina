package health

import (
	"context"
	"errors"
	"os/exec"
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

// runIoreg runs ioreg with args: it lists what the kernel holds, nothing
// reaches a drive.
func runIoreg(args []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ioregTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/sbin/ioreg", args...).Output() //nolint:gosec // G204: a fixed system program with fixed arguments
}

// ioregArgs list each IOBlockStorageDriver with its child IOMedia as an
// XML property list (see ioreg.go). Without -l ioreg prints the
// properties of the drivers only, not their media's BSD names.
var ioregArgs = []string{"-r", "-c", "IOBlockStorageDriver", "-d", "2", "-l", "-w0", "-a"}

var errNoStatistics = errors.New("ioreg lists no I/O statistics for the disk")

// ioregStatistics reads every whole disk's I/O counters from the IORegistry
// (see ioreg.go): kernel counters, nothing reaches a drive.
func ioregStatistics() (map[string]ioCounters, error) {
	out, err := runIoreg(ioregArgs)
	if err != nil {
		return nil, err
	}
	return parseIoregStatistics(out, time.Now())
}

// macDiskAwake reports whether dev (/dev/disk2) is known to be awake from
// its I/O counters (see activity). False when they cannot be read: an APFS
// container's synthesized disk, for one, has no IOBlockStorageDriver of
// its own (see macCountersDevice).
func macDiskAwake(dev Device) bool {
	name := macBSDName(dev.Path)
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
