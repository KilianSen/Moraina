//go:build unix

package scan

import (
	"errors"
	"syscall"
)

// refreshVolOf returns volume information for listing folders again.
// There is none on Unix: hard links are told apart by their link count.
func refreshVolOf(v *volInfo, _ *Scan) *volInfo { return v }

// isNotDir reports whether err says a path is not a folder.
func isNotDir(err error) bool { return errors.Is(err, syscall.ENOTDIR) }

// linkCount is not needed on Unix, where the listing has link counts.
func linkCount(string) uint32 { return 0 }
