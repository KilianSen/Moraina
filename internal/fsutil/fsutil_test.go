package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// Lock keeps a second holder out until the first lets go.
func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.json")
	unlock := Lock(path)
	var mu sync.Mutex
	order := []string{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		u := Lock(path)
		mu.Lock()
		order = append(order, "second")
		mu.Unlock()
		u()
	}()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	order = append(order, "first")
	mu.Unlock()
	unlock()
	<-done
	if len(order) != 2 || order[0] != "first" {
		t.Errorf("order = %v", order)
	}
}

// A saved file gets the mode of the file it replaces, else 0666 less the
// umask; saving over a link writes where it points.
func TestSaveModeAndTarget(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "report.html")
	if m := SaveMode(dest); m != 0o666&^umask {
		t.Errorf("new file mode %o", m)
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(dest, nil, 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dest, 0o640); err != nil {
			t.Fatal(err)
		}
		if m := SaveMode(dest); m != 0o640 {
			t.Errorf("replaced file mode %o", m)
		}
		link := filepath.Join(dir, "link.html")
		if err := os.Symlink(dest, link); err != nil {
			t.Fatal(err)
		}
		want, _ := filepath.EvalSymlinks(dest)
		if got := SaveTarget(link); got != want {
			t.Errorf("SaveTarget(link) = %q", got)
		}
	}
	if got := SaveTarget(dest); got != dest {
		t.Errorf("SaveTarget = %q", got)
	}
}
