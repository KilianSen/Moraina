//go:build !windows

package logfile

// stderrMissing: elsewhere the log goes to stderr (the terminal, the
// journal or the session log).
func stderrMissing() bool { return false }

func elevated() bool { return false }
