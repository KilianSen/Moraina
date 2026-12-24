package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// closedPipe reports whether err is a write to a pipe whose reader has
// closed it: ERROR_NO_DATA ("The pipe is being closed") or
// ERROR_BROKEN_PIPE.
func closedPipe(err error) bool {
	return errors.Is(err, windows.ERROR_NO_DATA) || errors.Is(err, windows.ERROR_BROKEN_PIPE)
}
