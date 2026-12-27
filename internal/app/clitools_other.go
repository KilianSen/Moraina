//go:build !darwin && !windows

package app

import "errors"

// runAdmin is for macOS.
func runAdmin(string) error { return errors.ErrUnsupported }

// exeOnPath is for Windows.
func exeOnPath() (checked, on bool) { return false, false }
