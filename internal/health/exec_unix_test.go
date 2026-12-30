//go:build unix

package health

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// At the deadline the whole process group goes, a helper the program
// started included.
func TestOwnProcessGroupKillsHelpers(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `sleep 30 & echo $! > "$1"; wait`, "sh", pidFile)
	ownProcessGroup(cmd)
	cmd.WaitDelay = time.Second
	start := time.Now()
	if err := cmd.Run(); err == nil {
		t.Fatal("the program was not stopped")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("stopping took %v", time.Since(start))
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		// The orphaned helper is reaped by init once killed.
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the helper outlived the deadline")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
