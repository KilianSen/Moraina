package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRecyclable(t *testing.T) {
	refused := []string{
		`C:\tmp\victim.`,
		`C:\tmp\trailing \file.txt`,
		`C:\` + strings.Repeat("a", 300),
		`\\server\share\file.txt`,
	}
	for _, p := range refused {
		if err := recyclable(p, 0); !errors.Is(err, errNotRecyclable) {
			t.Errorf("recyclable(%q) = %v, want errNotRecyclable", p, err)
		}
	}
	for _, p := range []string{`C:\Users\someone\file.txt`, `C:\a\.hidden\b.txt`, `C:\a\..\b`} {
		if err := recyclable(p, len(p)); err != nil {
			t.Errorf("recyclable(%q) = %v, want nil", p, err)
		}
	}
	// A short folder whose contents are too deep for the Recycle Bin.
	if err := recyclable(`C:\a\folder`, windows.MAX_PATH); !errors.Is(err, errNotRecyclable) {
		t.Errorf("a folder holding a %d-character path: %v", windows.MAX_PATH, err)
	}
}

// The deepest path in a folder is checked before anything is moved: this
// never reaches the Recycle Bin.
func TestCanTrashDeepFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := expectOf(t, dir)
	want.Longest = len(dir) + 300
	if err := CanTrash(dir, want); !errors.Is(err, errNotRecyclable) {
		t.Errorf("CanTrash(deep folder) = %v, want errNotRecyclable", err)
	}
}

func TestSubstTarget(t *testing.T) {
	if !substTarget(`\??\C:\Users\someone\proj`) {
		t.Error("a subst target was not recognized")
	}
	for _, s := range []string{`\Device\HarddiskVolume3`, `\Device\LanmanRedirector\;Z:0000\server\share`, ""} {
		if substTarget(s) {
			t.Errorf("%q taken for a subst drive", s)
		}
	}
	// The system drive is a real volume.
	if sys := os.Getenv("SystemDrive"); sys != "" && substTarget(dosDevice(sys)) {
		t.Errorf("%s taken for a subst drive (%s)", sys, dosDevice(sys))
	}
}

func TestSystemFoldersWindows(t *testing.T) {
	profile, err := windows.KnownFolderPath(windows.FOLDERID_Profile, 0)
	if err != nil {
		t.Skip(err)
	}
	users := filepath.Dir(profile)
	refused := []string{
		os.Getenv("SystemRoot"), os.Getenv("ProgramFiles"), os.Getenv("ProgramData"),
		`C:\`, users, profile, filepath.Join(users, "Public"), filepath.Join(users, "someone-else"),
		filepath.Join(profile, "Desktop"), filepath.Join(profile, "AppData"),
		filepath.Join(profile, "AppData", "Local"), filepath.Join(profile, "AppData", "Roaming"),
		strings.ToUpper(profile),
	}
	for _, p := range refused {
		if p == "" {
			continue
		}
		if err := CheckSystem(p); !errors.Is(err, ErrSystemFolder) {
			t.Errorf("CheckSystem(%q) = %v, want ErrSystemFolder", p, err)
		}
	}
	allowed := []string{
		filepath.Join(profile, "AppData", "Local", "Temp", "x"),
		filepath.Join(profile, "Downloads", "setup.exe"),
		filepath.Join(os.Getenv("SystemRoot"), "Temp", "x.log"),
		filepath.Join(users, "someone-else", "file.txt"),
		`D:\data\old`,
	}
	for _, p := range allowed {
		if err := CheckSystem(p); err != nil {
			t.Errorf("CheckSystem(%q) = %v, want nil", p, err)
		}
	}
	if !strings.Contains(CheckSystem(profile).Error(), "DiskVis never moves it to the trash") {
		t.Errorf("message: %v", CheckSystem(profile))
	}
}
