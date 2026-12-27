package health

import (
	"os"
	"path/filepath"
	"time"
)

// diskActivity is the disks' last I/O counters.
var diskActivity activity

// blockAwake reports whether the block device name (sda) is known to be
// awake from its I/O counters (see activity); nothing reaches the drive.
func blockAwake(name string) bool {
	return diskActivity.awake(name, func() (ioCounters, error) {
		b, err := os.ReadFile(filepath.Join(sysBlock, name, "stat")) //nolint:gosec // G304: a sysfs attribute
		if err != nil {
			return ioCounters{}, err
		}
		return parseBlockStat(string(b), time.Now())
	}, time.Sleep)
}
