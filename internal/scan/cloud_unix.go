//go:build unix && !darwin

package scan

import (
	"os"

	"golang.org/x/sys/unix"
)

// dataless is false: only macOS has dataless placeholders.
func dataless(*unix.Stat_t) bool { return false }

// cloudDir is false: listDir reports no folder whose listing is elsewhere.
func cloudDir(string) bool { return false }

// stdCloud is false: no placeholders the standard library can tell apart.
func stdCloud(os.FileInfo) bool { return false }
