package fsutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// shortForm returns the 8.3 short spelling of the existing path p,
// skipping the test if the volume makes no short names.
func shortForm(t *testing.T, p string) string {
	t.Helper()
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(name, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) >= len(buf) {
		t.Skipf("no short name for %s: %v", p, err)
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(short, p) || !strings.Contains(short, "~") {
		t.Skipf("no 8.3 names on the volume of %s", p)
	}
	return short
}

// LongForm expands the short names of the existing part of a path and
// keeps the rest as written.
func TestLongForm(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a folder with a long name")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	short := shortForm(t, dir)
	long, ok := getLongPathName(short) // the temporary folder itself may be short
	if !ok {
		t.Fatal("no long name")
	}
	for _, c := range []struct{ in, want string }{
		{short, long},
		{short + `\`, long},
		{filepath.Join(short, "not there", "x~1.txt"), filepath.Join(long, "not there", "x~1.txt")},
		{long, long},
		{`Z:\NOSUCH~1\x`, `Z:\NOSUCH~1\x`},
	} {
		if got := LongForm(c.in); !strings.EqualFold(got, c.want) {
			t.Errorf("LongForm(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if !strings.HasSuffix(long, "a folder with a long name") {
		t.Errorf("long form %q", long)
	}
}
