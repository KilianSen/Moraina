package scan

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

// A scan root given with short (8.3) names is looked up in the MFT by its
// long names: "C:\PROGRA~1" is no name in the MFT, and the scan would fall
// back to listing.
func TestMFTRootLongNames(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Program Files Like")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	got := mftRoot(shortForm(t, dir))
	if strings.Contains(got, "~") || !strings.EqualFold(filepath.Base(got), "Program Files Like") {
		t.Fatalf("mftRoot = %q, want the long form of %q", got, dir)
	}
}
