package fileops

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

var openMarker = flag.String("open-marker", "", "file TestOpenMarker writes (set by TestShellExecuteAsUser)")

// TestOpenMarker is the program TestShellExecuteAsUser has Explorer start.
func TestOpenMarker(t *testing.T) {
	if *openMarker == "" {
		t.Skip("only run by TestShellExecuteAsUser")
	}
	if err := os.WriteFile(*openMarker, []byte("started"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestShellExecuteAsUser has the desktop's Explorer start this test
// binary, hidden, the way an elevated Moraina opens files: it must run
// (as the signed-in user; here the tests already run as that user).
func TestShellExecuteAsUser(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a program through Explorer")
	}
	err := withCOM(func() error {
		shell, err := desktopShell()
		if err == nil {
			shell.release()
		}
		return err
	})
	if err != nil {
		t.Skipf("no desktop Explorer to ask (a service session?): %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "marker with spaces")
	args := `-test.run=^TestOpenMarker$ "-open-marker=` + marker + `"`
	if err := shellExecuteAsUser(exe, args, windows.SW_HIDE); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if b, err := os.ReadFile(marker); err == nil && strings.TrimSpace(string(b)) == "started" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the program Explorer was asked to start did not run")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
