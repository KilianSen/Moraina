package app

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// errCLICanceled: the user canceled the administrator prompt.
var errCLICanceled = errors.New("canceled")

// runAdmin runs the shell script as root through osascript, which asks for
// an administrator's password.
func runAdmin(script string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	//nolint:gosec // a fixed program; the script is built by installScript/uninstallScript with quoted paths
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", adminArgs(script)...).CombinedOutput()
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(out))
	if strings.Contains(msg, "(-128)") { // "User canceled."
		return errCLICanceled
	}
	return fmt.Errorf("%w: %s", err, msg)
}

// exeOnPath is for Windows.
func exeOnPath() (checked, on bool) { return false, false }
