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

// dropInheritedOverride unsets $MORAINA_CONFIG_DIR if elevated, and logs
// that it did; it reports whether it did.
func dropInheritedOverride(elevated bool) bool {
	d, ok := os.LookupEnv(EnvOverride)
	if !elevated || !ok {
		return false
	}
	log.Printf("ignoring %s=%q: not honoured as administrator", EnvOverride, d)
	_ = os.Unsetenv(EnvOverride)
	return true
}
