//go:build !windows

package configdir

import "os"

// processElevated reports whether the process runs as root (through sudo,
// pkexec or otherwise).
func processElevated() bool {
	return os.Geteuid() == 0
}
