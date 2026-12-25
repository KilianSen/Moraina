package health

import (
	"os/exec"
	"syscall"
)

// createNoWindow keeps a console program from flashing a console window.
const createNoWindow = 0x08000000

// hideWindow runs cmd without a console window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// ownProcessGroup does nothing on Windows: the context's end terminates
// smartctl.exe (TerminateProcess), which starts no helpers.
func ownProcessGroup(*exec.Cmd) {}
