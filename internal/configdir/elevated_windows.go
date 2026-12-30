package configdir

import "golang.org/x/sys/windows"

// processElevated reports whether the process runs with an elevated
// (administrator's) token.
func processElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}
