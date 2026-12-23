//go:build !windows

package health

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// smartctlCandidates are the system folders smartctl is installed to, in
// order. They are looked in after PATH (unelevated), and alone as root.
// Homebrew's folders belong to the user who installed it, so root does not
// take a smartctl from them (see smartctlTrusted).
func smartctlCandidates() []string {
	if runtime.GOOS == "darwin" {
		return []string{"/opt/homebrew/sbin/smartctl", "/usr/local/sbin/smartctl", "/opt/local/sbin/smartctl", "/usr/local/bin/smartctl"}
	}
	return []string{"/usr/sbin/smartctl", "/usr/local/sbin/smartctl", "/sbin/smartctl"}
}

// smartctlTrusted reports whether root may run the smartctl at path: the
// file (after links), its folder and the folder of the link are owned by
// root and writable by no one else.
func smartctlTrusted(path string) bool {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for _, p := range []string{target, filepath.Dir(target), filepath.Dir(path)} {
		st, err := os.Stat(p)
		if err != nil {
			return false
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok || !rootOnlyWritable(sys.Uid, st.Mode()) {
			return false
		}
	}
	return true
}
