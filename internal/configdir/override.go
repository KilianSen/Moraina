package configdir

import (
	"log"
	"os"
	"testing"
)

// An elevated process (an administrator's token on Windows, root on
// Unix) does not take its config folder from the environment it
// inherited: a program running as the user, without administrator
// rights, can set $MORAINA_CONFIG_DIR for the user's next processes
// (HKCU\Environment on Windows, a shell profile on Unix) to a folder it
// controls, and its links would then lead the administrator's process to
// read, write and delete elsewhere. The elevated instance chooses its
// folder itself (and may set the variable for itself afterwards: this
// runs first, when the package is initialised). Test binaries keep it, so
// that tests run as administrator never touch the real folder.
func init() {
	dropInheritedOverride(processElevated() && !testing.Testing())
}

// droppedOverride: init dropped an inherited $MORAINA_CONFIG_DIR.
var droppedOverride bool

// DroppedOverride reports whether this elevated process inherited
// $MORAINA_CONFIG_DIR and dropped it. Someone wanted another folder than
// the user's own, or a program planted the variable: either way the
// caller should not fall back to the real folder, but use a private one.
func DroppedOverride() bool { return droppedOverride }

// dropInheritedOverride unsets $MORAINA_CONFIG_DIR if elevated, and logs
// that it did; it reports whether it did. The log goes to stderr: an
// elevated process never logs to a file (internal/logfile), so logging
// later would reach no file either.
func dropInheritedOverride(elevated bool) bool {
	d, ok := os.LookupEnv(EnvOverride)
	if !elevated || !ok {
		return false
	}
	log.Printf("ignoring %s=%q: not honoured as administrator", EnvOverride, d)
	_ = os.Unsetenv(EnvOverride)
	droppedOverride = true
	return true
}
