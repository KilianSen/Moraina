package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"moraina/internal/configdir"
)

// TestSingleInstanceIDIsADBusName checks the rule Wails applies on Linux
// (single_instance_linux.go, singleInstanceNames): every dot-separated
// element is non-empty, does not start with a digit and holds only
// [A-Za-z0-9_-]. A hash starting with a digit made the lock fail, and
// Moraina exit, for most config folders.
func TestSingleInstanceIDIsADBusName(t *testing.T) {
	for i := range 64 {
		t.Setenv(configdir.EnvOverride, filepath.Join(t.TempDir(), strconv.Itoa(i)))
		id := singleInstanceID()
		for el := range strings.SplitSeq(id, ".") {
			if el == "" || el[0] >= '0' && el[0] <= '9' {
				t.Fatalf("%q: element %q is empty or starts with a digit", id, el)
			}
			if strings.Trim(el, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
				t.Fatalf("%q: element %q has a character D-Bus does not allow", id, el)
			}
		}
	}
}

func TestAppImagePath(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "Moraina.AppImage")
	if err := os.WriteFile(img, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	mount := filepath.Join(dir, ".mount_abc")
	exe := filepath.Join(mount, "usr", "bin", "moraina")
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cases := []struct {
		name string
		exe  string
		env  map[string]string
		want string
	}{
		{"in the AppImage", exe, map[string]string{"APPIMAGE": img, "APPDIR": mount}, img},
		{"no AppImage", exe, map[string]string{}, ""},
		{
			"inherited from another AppImage", filepath.Join(dir, "usr", "bin", "moraina"),
			map[string]string{"APPIMAGE": img, "APPDIR": mount},
			"",
		},
		{
			"sibling folder with the same prefix", filepath.Join(dir, ".mount_abcd", "moraina"),
			map[string]string{"APPIMAGE": img, "APPDIR": mount},
			"",
		},
		{"relative APPIMAGE", exe, map[string]string{"APPIMAGE": "Moraina.AppImage", "APPDIR": mount}, ""},
		{"AppImage gone", exe, map[string]string{"APPIMAGE": filepath.Join(dir, "gone.AppImage"), "APPDIR": mount}, ""},
		{"AppImage is a folder", exe, map[string]string{"APPIMAGE": dir, "APPDIR": mount}, ""},
	}
	for _, c := range cases {
		if got := appImagePath(c.exe, env(c.env)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
