//go:build server

package configdir

// keepOverride: a server build keeps $MORAINA_CONFIG_DIR even when
// elevated. It is a test harness (tools/screenshots) that never acts as
// administrator, and without the variable it would use the runner's folder.
const keepOverride = true
