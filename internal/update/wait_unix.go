//go:build unix

package update

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// WaitForExit waits up to timeout for the process pid to exit.
func WaitForExit(pid int, timeout time.Duration) {
	if pid <= 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// detach starts the process in a session of its own, so that it outlives
// this one.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
