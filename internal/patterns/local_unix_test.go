//go:build unix

package patterns

import (
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// A project file that is not a plain file is not read: reading a named
// pipe, like reading a cloud placeholder, would block until someone wrote
// to it, stalling the scan that asked (see openLocal).
func TestProjectFileNotPlain(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"package.json", "pnpm-workspace.yaml", ".gitignore"} {
		if err := syscall.Mkfifo(filepath.Join(dir, n), 0o600); err != nil {
			t.Skipf("no named pipe: %v", err)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		m := compile(t, runtime.GOOS)
		if d := m.readInfo(dir); d.members != nil || d.ignore != nil {
			t.Errorf("read a named pipe: %+v", d)
		}
		if got := m.readGitignore(filepath.Join(dir, ".gitignore")); got != nil {
			t.Errorf("read a named pipe: %v", got)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("blocked reading a named pipe")
	}
}
