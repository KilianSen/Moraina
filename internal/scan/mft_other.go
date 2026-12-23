//go:build !windows

package scan

import "errors"

// openMFT is only implemented on Windows.
func openMFT(string) (*mftSource, error) {
	return nil, errors.New("reading the MFT is only supported on Windows")
}

// isVolumeRoot is only needed where the MFT can be read.
func isVolumeRoot(string) bool { return false }
