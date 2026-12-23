package patterns

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func shortPath(t *testing.T, p string) string {
	t.Helper()
	u, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, syscall.MAX_PATH)
	n, err := syscall.GetShortPathName(u, &buf[0], uint32(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	return syscall.UTF16ToString(buf[:n])
}

// TestShortNames checks that a rule path spelled with 8.3 short names (as
// %LOCALAPPDATA% sometimes is) also matches the long path a scan sees.
func TestShortNames(t *testing.T) {
	long, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	long = filepath.Join(long, "A Long Directory Name")
	if err := os.Mkdir(long, 0o750); err != nil {
		t.Fatal(err)
	}
	short := shortPath(t, long)
	if strings.EqualFold(short, long) {
		t.Skip("8.3 names are disabled on this volume")
	}
	if a := hostAliases(filepath.Join(short, "cache")); !containsFold(a, filepath.Join(long, "cache")) {
		t.Fatalf("hostAliases(%s) = %v, want %s", short, a, long)
	}

	env := HostEnv()
	env.Getenv = func(v string) string {
		if v == "LOCALAPPDATA" {
			return short
		}
		return ""
	}
	m, err := Compile(rulesJSON, env)
	if err != nil {
		t.Fatal(err)
	}
	assertTags(t, matched(t, m, long, ls("Temp/", "npm-cache/")), map[string]string{"Temp": "os-temp", "npm-cache": "npm-cache"})
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
