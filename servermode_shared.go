package main

import (
	"errors"
	"time"
)

// errServerMode refuses what a server build (servermode.go) does not do.
var errServerMode = errors.New("not available in server mode")

// appNow is the time ages and the like are worked out against: time.Now,
// except in a server build started with MORAINA_FAKE_NOW (servermode.go).
var appNow = time.Now
