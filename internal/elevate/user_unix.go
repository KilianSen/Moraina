//go:build !windows

package elevate

import (
	"os"
	"strconv"
)

// CurrentUser returns the uid this process runs as.
func CurrentUser() string { return strconv.Itoa(os.Getuid()) }
