//go:build unix

package scan

import "strconv"

// stuckKey returns the volume listing calls left behind are counted by:
// the device of the scan root, once it is known (dev 0: not yet).
func stuckKey(_ string, dev uint64) string {
	if dev == 0 {
		return ""
	}
	return "dev " + strconv.FormatUint(dev, 10)
}

// volumeName names the volume in a message: by the scan root, as the
// device number means nothing to a user.
func volumeName(_, root string) string { return "The drive of " + root }

// osThread: a thread blocked in a Unix file system call (a hard NFS
// mount) cannot be made to give up from outside; only the count of calls
// left behind caps them.
type osThread struct{}

func lockThread() *osThread  { return nil }
func unlockThread(*osThread) {}
func (*osThread) cancelIO()  {}
