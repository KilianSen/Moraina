package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A folder is an installer's only if DiskVis's uninstall entry names it:
// another program's uninstall.exe beside a portable DiskVis is not enough
// (the updater would run the installer into that program's folder).
func TestInstalledByNeedsTheUninstallEntry(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "uninstall.exe"), []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if installedBy(dir, nil) {
		t.Error("a folder with some uninstall.exe counts as DiskVis's install folder")
	}
	if installedBy(dir, []string{filepath.Join(dir, "elsewhere")}) {
		t.Error("a folder the entry does not name counts as the install folder")
	}
	if !installedBy(dir, []string{strings.ToUpper(dir) + `\`}) {
		t.Error("the registered folder is not recognised in other case or with a trailing backslash")
	}
	if !installedBy(dir, []string{dir}) {
		t.Error("the registered folder is not recognised")
	}
}

func TestEntryDir(t *testing.T) {
	for _, c := range []struct{ loc, uninst, want string }{
		{`C:\Program Files\KilianSen\DiskVis`, `"C:\Other\uninstall.exe"`, `C:\Program Files\KilianSen\DiskVis`},
		{"", `"C:\Program Files\KilianSen\DiskVis\uninstall.exe"`, `C:\Program Files\KilianSen\DiskVis`},
		{"", `C:\Tools\DiskVis\uninstall.exe`, `C:\Tools\DiskVis`},
		{"  ", `  `, ""},
		{"", "", ""},
		{"relative", "", ""},
	} {
		if got := entryDir(c.loc, c.uninst); got != c.want {
			t.Errorf("entryDir(%q, %q) = %q, want %q", c.loc, c.uninst, got, c.want)
		}
	}
}
