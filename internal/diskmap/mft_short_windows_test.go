package diskmap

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

// The disk map finds a scan root given with short (8.3) names in the MFT
// by its long names ("the scan root's folder "RUNNER~1" is not a plain
// folder in the MFT").
func TestRootRelLongNames(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Program Files Like")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	vol := filepath.VolumeName(dir) + `\`
	rel, err := rootRel(shortForm(t, dir), vol)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range rel {
		if strings.Contains(name, "~") {
			t.Errorf("short name %q in %q", name, rel)
		}
	}
	if len(rel) == 0 || rel[len(rel)-1] != "Program Files Like" {
		t.Errorf("rel = %q", rel)
	}
}
