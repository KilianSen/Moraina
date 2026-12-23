package logfile

import (
	"diskvis/internal/elevate"

	"golang.org/x/sys/windows"
)

// stderrMissing reports whether the process has no standard error, as a
// GUI program started without redirection.
func stderrMissing() bool {
	h, err := windows.GetStdHandle(windows.STD_ERROR_HANDLE)
	return err != nil || h == 0 || h == windows.InvalidHandle
}

func elevated() bool { return elevate.IsElevated() }
