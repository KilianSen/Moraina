package patterns

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"moraina/internal/fsutil"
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

// TestSubstDrive checks with a real subst drive (no administrator rights
// needed; removed when the test ends) that the host's rules see through
// it: a folder of %LOCALAPPDATA% scanned as Q:\... is still that folder.
func TestSubstDrive(t *testing.T) {
	local, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	drive := substDrive(t, local)
	env := HostEnv()
	env.Getenv = func(v string) string {
		if v == "LOCALAPPDATA" {
			return local
		}
		return ""
	}
	m, err := Compile(rulesJSON, env)
	if err != nil {
		t.Fatal(err)
	}
	assertTags(t, matched(t, m, drive+`\`, ls("Temp/", "npm-cache/", "photos/")),
		map[string]string{"Temp": "os-temp", "npm-cache": "npm-cache"})
}

// substDrive maps a free drive letter to dir with subst for the test and
// returns it ("Q:"); the mapping is removed when the test ends.
func substDrive(t *testing.T, dir string) string {
	t.Helper()
	for c := byte('P'); c <= 'Y'; c++ {
		drive := string(c) + ":"
		if _, err := os.Stat(drive + `\`); err == nil {
			continue
		}
		if err := exec.CommandContext(t.Context(), "subst", drive, dir).Run(); err != nil {
			continue
		}
		t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "subst", drive, "/D").Run() })
		deadline := time.Now().Add(5 * time.Second)
		// Another test process may have used the letter a moment ago:
		// wait until it stands for dir.
		for !strings.EqualFold(filepath.Clean(fsutil.DriveAlias(drive+`\`)), filepath.Clean(dir)) && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		return drive
	}
	t.Skip("no drive letter could be mapped with subst")
	return ""
}
