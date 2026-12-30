package fsutil

import (
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

// driveTTL is how long the table of drive aliases is reused: drive
// letters are mapped rarely, and rules ask for every folder a scan reads.
const driveTTL = 2 * time.Second

// driveTable is what each drive letter stands for ("" for a plain volume
// or no drive), as of when it was read.
type driveTable struct {
	at     time.Time
	target [26]string
}

var (
	drives       atomic.Pointer[driveTable]
	drivesReload sync.Mutex
	// queryDrive is what QueryDosDevice says the drive "X:" is; tests
	// replace it.
	queryDrive = queryDosDevice
)

func driveAlias(path string) string {
	c := driveLetter(path)
	if c == 0 {
		return ""
	}
	t := currentDrives()
	root := t.target[c-'A']
	if root == "" {
		return ""
	}
	return replaceDrive(path, root)
}

// currentDrives returns the table of drive aliases, read again when it is
// older than driveTTL.
func currentDrives() *driveTable {
	if t := drives.Load(); t != nil && time.Since(t.at) < driveTTL {
		return t
	}
	drivesReload.Lock()
	defer drivesReload.Unlock()
	if t := drives.Load(); t != nil && time.Since(t.at) < driveTTL {
		return t
	}
	host, _ := os.Hostname()
	t := &driveTable{at: time.Now()}
	mask, _ := windows.GetLogicalDrives()
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		if target := queryDrive(string(rune('A'+i)) + ":"); target != "" {
			t.target[i] = dosTarget(target, host)
		}
	}
	drives.Store(t)
	return t
}

// forgetDrives makes the next DriveAlias read the drive letters again.
func forgetDrives() { drives.Store(nil) }

func queryDosDevice(drive string) string {
	name, err := windows.UTF16PtrFromString(drive)
	if err != nil {
		return ""
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.QueryDosDevice(name, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		return ""
	}
	// The answer is a list of strings; the first is the current mapping.
	return windows.UTF16ToString(buf[:n])
}
