package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFinderRefused(t *testing.T) {
	for msg, want := range map[string]bool{
		"execution error: Not authorized to send Apple events to Finder. (-1743): exit status 1": true,
		"execution error: Finder got an error: AppleEvent timed out. (-1712): exit status 1":     false,
		"(-1744)": true,
		"-17430":  false,
	} {
		if got := finderRefused(errors.New(msg)); got != want {
			t.Errorf("%q: %v, want %v", msg, got, want)
		}
	}
}

func TestFirmlinkAlias(t *testing.T) {
	targets := readFirmlinks("/nonexistent") // the built-in list
	for in, want := range map[string]string{
		"/System/Volumes/Data/Users/me/Documents": "/Users/me/Documents",
		"/System/Volumes/Data/users/me":           "/Users/me",
		"/System/Volumes/Data/Users":              "/Users",
		"/System/Volumes/Data/usr/local/bin":      "/usr/local/bin",
		"/System/Volumes/Data/usr/libexec":        "",
		"/System/Volumes/Data/.Spotlight-V100":    "",
		"/System/Volumes/Data":                    "",
		"/System/Volumes/DataX/Users":             "",
		"/Users/me":                               "",
	} {
		if got := firmlinkAliasIn(in, targets); got != want {
			t.Errorf("firmlinkAliasIn(%q) = %q, want %q", in, got, want)
		}
	}
	// This Mac's own firmlinks file names at least /Users.
	if got := firmlinkAlias("/System/Volumes/Data/Users/x"); got != "/Users/x" {
		t.Errorf("firmlinkAlias = %q, want /Users/x", got)
	}
}

// The data volume's mount point is another name for the home folder and
// everything behind a firmlink: the rules hold there too. Only CanTrash
// runs, nothing is moved.
func TestCanTrashDataVolumeSpelling(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || !strings.HasPrefix(home, "/Users/") {
		t.Skip("no home folder in /Users")
	}
	data := "/System/Volumes/Data" + home
	if _, err := os.Lstat(data); err != nil {
		t.Skip("no data volume:", err)
	}
	for _, p := range []string{data, filepath.Join(data, "Documents"), filepath.Join(data, "Desktop")} {
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		if err := CanTrash(p, Expect{Kind: KindDir}); !errors.Is(err, ErrSystemFolder) {
			t.Errorf("CanTrash(%q) = %v, want ErrSystemFolder", p, err)
		}
	}
	trash := filepath.Join(data, ".Trash")
	if _, err := os.Lstat(trash); err == nil {
		if err := CanTrash(trash, Expect{Kind: KindDir}); !errors.Is(err, ErrProtected) {
			t.Errorf("CanTrash(%q) = %v, want ErrProtected", trash, err)
		}
	}
	// A path protected in the settings under one name covers the other.
	if err := CheckProtected(filepath.Join(data, "Projects", "x"), []string{filepath.Join(home, "Projects")}); err == nil {
		t.Error("CheckProtected let the data volume name through")
	}
	if err := CheckProtected(filepath.Join(home, "Projects", "x"), []string{filepath.Join(data, "Projects")}); err == nil {
		t.Error("CheckProtected let the firmlinked name through")
	}
}

// Volume roots are refused: Finder would eject them. Only CanTrash runs.
func TestCanTrashVolumeRoot(t *testing.T) {
	for _, p := range []string{"/System/Volumes/Data", "/System/Volumes/Preboot", "/System/Volumes/VM"} {
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		if err := CanTrash(p, Expect{Kind: KindDir}); err == nil {
			t.Errorf("CanTrash(%q) allowed a volume root", p)
		}
	}
}
