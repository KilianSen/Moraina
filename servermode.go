//go:build server

package main

import (
	"log"
	"os"
	"time"
)

// serverMode: this is a server build (go build -tags server), which runs
// without a window and serves the interface over HTTP to a browser. The
// README screenshots are taken from it (tools/screenshots). It updates
// nothing, takes no single instance lock, starts no elevated copy, shows no
// notifications and leaves autostart and the context menu alone: none of
// that belongs to a headless test run.
const serverMode = true

// fakeNowEnv names the environment variable that stops the clock of a
// server build at a fixed time (RFC 3339), for screenshots that come out
// the same on every run: the ages, the cleanup's "not used for a year" and
// the other figures worked out against now (appNow). The desktop app
// ignores it.
const fakeNowEnv = "MORAINA_FAKE_NOW"

func init() {
	v := os.Getenv(fakeNowEnv)
	if v == "" {
		return
	}
	clock, err := stoppedClock(v)
	if err != nil {
		log.Printf("%s: %v (the real clock is used)", fakeNowEnv, err)
		return
	}
	appNow = clock
}

// stoppedClock returns a clock that always reads v (RFC 3339).
func stoppedClock(v string) (func() time.Time, error) {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, err
	}
	return func() time.Time { return t }, nil
}
