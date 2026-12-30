package health

import (
	"encoding/binary"
	"errors"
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
)

// diskActivity is the disks' last I/O counters.
var diskActivity activity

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

// diskCounters reads the disk's I/O counters through hd (any access).
func diskCounters(hd windows.Handle) (ioCounters, error) {
	b, err := ioctl(hd, ioctlDiskPerformance, nil, diskPerformanceSize)
	if err != nil {
		return ioCounters{}, err
	}
	return parseDiskPerformance(b, time.Now())
}
