//go:build unix

package health

import (
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// ownProcessGroup starts cmd in a process group of its own and has the
// context's end kill the whole group: a smartctl given up on takes any
// helper it started along.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// The group's ID is smartctl's PID (Setpgid with Pgid 0).
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
