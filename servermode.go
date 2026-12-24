//go:build server

package main

// serverMode: this is a server build (go build -tags server), which runs
// without a window and serves the interface over HTTP to a browser. The
// README screenshots are taken from it (tools/screenshots). It updates
// nothing, takes no single instance lock, starts no elevated copy, shows no
// notifications and leaves autostart and the context menu alone: none of
// that belongs to a headless test run.
const serverMode = true
