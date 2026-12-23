//go:build unix

package scan

import "testing"

// hide does nothing: on Unix the dot name hides a file.
func hide(*testing.T, string) {}
