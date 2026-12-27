//go:build !server

package configdir

// keepOverride: the desktop app drops an inherited $MORAINA_CONFIG_DIR
// when elevated (override.go); a server build keeps it (keep_server.go).
const keepOverride = false
