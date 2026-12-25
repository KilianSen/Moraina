//go:build !darwin

package scan

// isMountPoint is only asked on macOS; see macDataVolume.
func isMountPoint(string) bool { return false }
