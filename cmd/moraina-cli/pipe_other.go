//go:build !windows

package main

import (
	"errors"
	"syscall"
)

// closedPipe reports whether err is a write to a pipe whose reader has
// closed it. Writing to such a stdout raises SIGPIPE, which ends the
// process before the error is seen, unless SIGPIPE is ignored.
func closedPipe(err error) bool {
	return errors.Is(err, syscall.EPIPE)
}
