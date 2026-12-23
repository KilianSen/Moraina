package fileops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// expectOf returns what Trash should expect for path, as a scan saw it.
func expectOf(t *testing.T, path string) Expect {
	t.Helper()
	want, err := identify(path)
	if err != nil {
		t.Fatal(err)
	}
	return want
}

// The checks run before any platform code, so these never reach the file
// manager or the trash.
func TestCheck(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	trash := func(p string) error { return Trash(p, Expect{}, 0) }
	for name, fn := range map[string]func(string) error{"Reveal": Reveal, "Open": Open, "Trash": trash} {
		if err := fn(missing); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s(missing) = %v, want ErrNotExist", name, err)
		}
		if err := fn("relative"); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("%s(relative) = %v, want ErrInvalid", name, err)
		}
	}
}

// verify refuses an item that was replaced or modified since the scan. Only
// verify is called, so nothing is moved.
func TestVerify(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	fileWant, dirWant := expectOf(t, file), expectOf(t, sub)
	if fileWant.Kind != KindFile || fileWant.Size != 5 || dirWant.Kind != KindDir {
		t.Fatalf("identify: file %+v, dir %+v", fileWant, dirWant)
	}
	if err := verify(file, fileWant); err != nil {
		t.Fatalf("unchanged file: %v", err)
	}
	if err := verify(sub, dirWant); err != nil {
		t.Fatalf("unchanged dir: %v", err)
	}

	changed := map[string]Expect{
		"size":  {Kind: KindFile, Size: 4, MTime: fileWant.MTime},
		"mtime": {Kind: KindFile, Size: 5, MTime: fileWant.MTime - 10},
		"kind":  {Kind: KindDir},
		"link":  {Kind: KindLink}, // e.g. a macOS firmlink row: shown as a link, really a directory
	}
	for name, want := range changed {
		if err := verify(file, want); !errors.Is(err, ErrChanged) {
			t.Errorf("verify(file, %s changed) = %v, want ErrChanged", name, err)
		}
	}
	if err := verify(sub, Expect{Kind: KindLink}); !errors.Is(err, ErrChanged) {
		t.Errorf("verify(dir as link) = %v, want ErrChanged", err)
	}

	// Replaced by a folder of the same name: refused through Trash, untouched.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0o755); err != nil {
		t.Fatal(err)
	}
	// CanTrash (no move, so no Recycle Bin is touched) checks what Trash
	// checks. On Windows a temporary folder that is not on a local fixed
	// drive is refused before the comparison: still a refusal.
	if err := CanTrash(file, fileWant); !errors.Is(err, ErrChanged) &&
		(runtime.GOOS != "windows" || err == nil || !strings.Contains(err.Error(), "Recycle Bin")) {
		t.Fatalf("Trash(replaced) = %v, want ErrChanged", err)
	}
	if err := Trash(file, fileWant, 0); err == nil {
		t.Fatal("Trash(replaced) moved it")
	}
	if fi, err := os.Stat(file); err != nil || !fi.IsDir() {
		t.Fatalf("replaced item was touched: %v", err)
	}

	// A newer mtime of the same size is a change too.
	f2 := filepath.Join(dir, "g.txt")
	if err := os.WriteFile(f2, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := expectOf(t, f2)
	if err := os.Chtimes(f2, time.Now(), time.Unix(want.MTime+100, 0)); err != nil {
		t.Fatal(err)
	}
	if err := verify(f2, want); !errors.Is(err, ErrChanged) {
		t.Fatalf("verify(touched) = %v, want ErrChanged", err)
	}
}

func TestProtected(t *testing.T) {
	var refused, allowed []string
	switch runtime.GOOS {
	case "windows":
		refused = []string{`C:\$Recycle.Bin\S-1-5-21\$R123.txt`, `D:\$RECYCLE.BIN`, `C:\System Volume Information\x`}
		allowed = []string{`C:\Users\me\Recycle.Bin.txt`, `C:\data\System Volume`}
	case "linux":
		t.Setenv("XDG_DATA_HOME", "/home/me/.local/share")
		refused = []string{"/home/me/.local/share/Trash", "/home/me/.local/share/Trash/files/x", "/mnt/usb/.Trash-1000/files/a", "/mnt/usb/.Trash/1000/files/a"}
		allowed = []string{"/home/me/.local/share/TrashCan", "/home/me/Trash", "/mnt/usb/Trash-1000"}
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skip(err)
		}
		refused = []string{filepath.Join(home, ".Trash", "a"), "/Volumes/USB/.Trashes/501/x", "/Volumes/USB/.Spotlight-V100"}
		allowed = []string{filepath.Join(home, "Trash"), "/Volumes/USB/data"}
	default:
		t.Skip("no protected folders on " + runtime.GOOS)
	}
	for _, p := range refused {
		if protectedPart(p) == "" {
			t.Errorf("protectedPart(%q) = \"\", want refused", p)
		}
	}
	for _, p := range allowed {
		if part := protectedPart(p); part != "" {
			t.Errorf("protectedPart(%q) = %q, want allowed", p, part)
		}
	}
}
