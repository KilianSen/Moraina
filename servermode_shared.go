package main

import "errors"

// errServerMode refuses what a server build (servermode.go) does not do.
var errServerMode = errors.New("not available in server mode")
