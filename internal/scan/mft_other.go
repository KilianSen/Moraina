//go:build !windows

package scan

import "errors"

// openMFT is only implemented on Windows.
func openMFT(string) (*mftSource, error) {
	return nil, errors.New("reading the MFT is only supported on Windows")
}
