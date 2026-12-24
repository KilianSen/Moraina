package fileops

import (
	"errors"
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

// longForm expands every short name of the existing part and keeps the
// rest as written.
func TestLongForm(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a folder with a long name")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	long := longName(dir) // the temporary folder itself may be short
	short := shortForm(t, dir)
	for _, c := range []struct{ in, want string }{
		{short, long},
		{short + `\`, long},
		{filepath.Join(short, "not there", "x~1.txt"), filepath.Join(long, "not there", "x~1.txt")},
		{dir, dir},
		{`Z:\NOSUCH~1\x`, `Z:\NOSUCH~1\x`},
	} {
		if got := longForm(c.in); !strings.EqualFold(got, c.want) {
			t.Errorf("longForm(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// A profile spelled with 8.3 short names is the profile: the acting
// user's own stays allowed, another user's refused, whichever way the
// path or the rules' folders are spelled.
func TestElevatedRulesShortNames(t *testing.T) {
	users := filepath.Join(t.TempDir(), "User Profiles")
	mine := filepath.Join(users, "runneradmin")
	theirs := filepath.Join(users, "runneradmin-other")
	for _, d := range []string{mine, theirs} {
		if err := os.MkdirAll(filepath.Join(d, "Downloads"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	myFile := filepath.Join(mine, "Downloads", "setup.exe")
	theirFile := filepath.Join(theirs, "Downloads", "setup.exe")
	for _, f := range []string{myFile, theirFile} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	shortMine, shortTheirs := shortForm(t, myFile), shortForm(t, theirFile)
	if filepath.Base(filepath.Dir(filepath.Dir(shortMine))) == "runneradmin" {
		t.Skip("the profile folder got no short name")
	}

	for _, r := range []elevatedRules{
		{profileParents: []string{users}, own: []string{mine}},
		{profileParents: []string{shortForm(t, users)}, own: []string{shortForm(t, mine)}},
	} {
		r = r.normalized()
		for _, p := range []string{myFile, shortMine, strings.ToUpper(shortMine)} {
			if err := r.check(p); err != nil {
				t.Errorf("rules %v: check(%q) = %v, want nil", r, p, err)
			}
		}
		for _, p := range []string{theirFile, shortTheirs} {
			if err := r.check(p); !errors.Is(err, ErrOtherUser) {
				t.Errorf("rules %v: check(%q) = %v, want ErrOtherUser", r, p, err)
			}
		}
	}
}

// Through the real rules, elevated and not: an item of the user's own
// spelled with short names (the runners' TEMP is C:\Users\RUNNER~1\...) is
// allowed, a system folder spelled short (C:\PROGRA~1) refused as
// administrator.
func TestCanTrashShortNames(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a folder with a long name")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "a file with a long name.txt")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	short := shortForm(t, f)
	for _, elevated := range []bool{false, true} {
		elevatedForTest(t, elevated)
		if self := currentSID(); self != "" {
			actingForTest(t, self)
		}
		if err := CanTrash(short, expectOf(t, f)); err != nil {
			t.Errorf("elevated %v: CanTrash(%q) = %v, want nil", elevated, short, err)
		}
	}

	pf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		t.Skip(err)
	}
	shortPF := shortForm(t, pf)
	elevatedForTest(t, true)
	if err := currentElevatedRules().check(filepath.Join(shortPF, "Some App", "app.exe")); !errors.Is(err, ErrInsideSystem) {
		t.Errorf("check(%s\\Some App\\app.exe) = %v, want ErrInsideSystem", shortPF, err)
	}
}
