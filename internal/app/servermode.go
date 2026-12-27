//go:build server

package app

import (
	"log"
	"net/netip"
	"os"
	"strings"
	"time"
)

// serverMode: this is a server build (go build -tags server), which runs
// without a window and serves the interface over HTTP to a browser. The
// README screenshots are taken from it (tools/screenshots). It updates
// nothing, takes no single instance lock, starts no elevated copy, shows no
// notifications and leaves autostart and the context menu alone: none of
// that belongs to a headless test run. Nor does its runner's config
// folder: it keeps its files in one of its own (useServerConfig).
//
// It is not meant to be deployed: it listens on this computer only
// (serverHostEnv) and refuses what acts on files or the desktop beyond
// scanning (moving to the trash, opening, revealing, saving scans and
// reports, the rules file: errServerMode), so that a page or program that
// reaches it can read what was scanned at most.
const serverMode = true

// serverHostEnv names the environment variable Wails takes the address to
// listen on from in a server build. Only a loopback address is honoured.
const serverHostEnv = "WAILS_SERVER_HOST"

// fakeNowEnv names the environment variable that stops the clock of a
// server build at a fixed time (RFC 3339), for screenshots that come out
// the same on every run: the ages, the cleanup's "not used for a year" and
// the other figures worked out against now (appNow). The desktop app
// ignores it.
const fakeNowEnv = "MORAINA_FAKE_NOW"

func init() {
	listenLocally()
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

// listenLocally replaces a $WAILS_SERVER_HOST that is not a loopback
// address (0.0.0.0, a network name) with localhost.
func listenLocally() {
	if v := os.Getenv(serverHostEnv); v != "" && !loopbackHost(v) {
		log.Printf("%s is not a loopback address: a server build listens on localhost only", serverHostEnv)
		_ = os.Setenv(serverHostEnv, "localhost")
	}
}

// loopbackHost reports whether host names this computer only: localhost
// or a loopback address (127.0.0.1, ::1, in brackets or not).
func loopbackHost(host string) bool {
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}
