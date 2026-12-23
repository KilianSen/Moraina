package watch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestWatchOverflow makes the notification buffer too small for one
// change: the watcher must report an overflow of the root, and go on.
func TestWatchOverflow(t *testing.T) {
	old := localBufSize
	localBufSize = 64
	t.Cleanup(func() { localBufSize = old })
	root := t.TempDir()
	w := startWatch(t, root)
	long := filepath.Join(root, strings.Repeat("x", 100)+".txt")
	if err := os.WriteFile(long, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, overflow := collect(t, w, 5*time.Second, func(_ map[string]bool, overflow bool) bool { return overflow })
	if !overflow || !got[root] {
		t.Fatalf("got %v, overflow %v; want an overflow of the root", got, overflow)
	}
	// Still watching: a short name fits.
	short := filepath.Join(root, "a")
	if err := os.WriteFile(short, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, _ = collect(t, w, 5*time.Second, func(got map[string]bool, _ bool) bool { return got[short] })
	if !got[short] {
		t.Fatalf("after the overflow, got %v; want %s", got, short)
	}
}

func TestParseNotify(t *testing.T) {
	// Two records, the second one truncated: only the first is read.
	rec := func(next uint32, name string) []byte {
		b := make([]byte, 12, 12+2*len(name))
		b[0], b[1] = byte(next), byte(next>>8)
		b[8] = byte(2 * len(name))
		for _, r := range name {
			b = append(b, byte(r), 0)
		}
		return b
	}
	buf := slices.Concat(rec(16, "ab"), rec(0, "a-much-longer-name")[:20])
	var got []string
	parseNotify(buf, `C:\r`, func(p string, _ bool) { got = append(got, p) })
	if len(got) != 1 || got[0] != `C:\r\ab` {
		t.Fatalf("got %v", got)
	}
	parseNotify([]byte{1, 2, 3}, `C:\r`, func(p string, _ bool) { t.Fatalf("parsed %s from garbage", p) })
}
