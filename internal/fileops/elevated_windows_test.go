package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// elevatedForTest makes systemContents act as in an elevated process.
func elevatedForTest(t *testing.T, elevated bool) {
	t.Helper()
	old := isElevated
	isElevated = func() bool { return elevated }
	t.Cleanup(func() { isElevated = old })
}

// As administrator, anything inside Windows' and programs' folders is
// refused; the user's own folders keep the usual rules. Only paths are
// compared: nothing is moved.
func TestSystemContentsElevated(t *testing.T) {
	win, err := windows.KnownFolderPath(windows.FOLDERID_Windows, 0)
	if err != nil {
		t.Skip(err)
	}
	profile, err := windows.KnownFolderPath(windows.FOLDERID_Profile, 0)
	if err != nil {
		t.Skip(err)
	}
	pf := os.Getenv("ProgramFiles")
	data := os.Getenv("ProgramData")
	inside := []string{
		filepath.Join(win, "Installer"),
		filepath.Join(win, "Installer", "1a2b3c.msi"),
		filepath.Join(win, "WinSxS", "Backup"),
		filepath.Join(win, "System32", "drivers"),
		strings.ToUpper(filepath.Join(win, "SoftwareDistribution")),
		filepath.Join(pf, "WindowsApps"),
		filepath.Join(pf, "Some App", "app.exe"),
		filepath.Join(data, "Microsoft", "Windows", "WER"),
		filepath.Join(data, "Package Cache", "{guid}", "setup.exe"),
	}
	own := []string{
		filepath.Join(profile, "Downloads", "setup.exe"),
		filepath.Join(profile, "AppData", "Local", "Temp", "x"),
		filepath.Join(data, "SomeVendor", "cache"),
		filepath.Dir(win) + "Windows.old",
		`D:\data\old`,
	}

	elevatedForTest(t, false)
	for _, p := range inside {
		if err := checkSystemContents(p, systemContents()); err != nil {
			t.Errorf("unelevated: %q refused: %v", p, err)
		}
	}

	elevatedForTest(t, true)
	for _, p := range inside {
		if err := checkSystemContents(p, systemContents()); !errors.Is(err, ErrInsideSystem) {
			t.Errorf("elevated: checkSystemContents(%q) = %v, want ErrInsideSystem", p, err)
		}
	}
	for _, p := range own {
		if err := checkSystemContents(p, systemContents()); err != nil {
			t.Errorf("elevated: checkSystemContents(%q) = %v, want nil", p, err)
		}
	}
}

// CanTrash makes the check, through links too: a junction in a temporary
// folder leading into Windows is refused as administrator. Nothing is moved.
func TestCanTrashInsideSystemThroughLink(t *testing.T) {
	win, err := windows.KnownFolderPath(windows.FOLDERID_Windows, 0)
	if err != nil {
		t.Skip(err)
	}
	link := filepath.Join(t.TempDir(), "win")
	junction(t, link, win)
	target := filepath.Join(link, "notepad.exe")
	if _, err := os.Lstat(target); err != nil {
		t.Skip(err)
	}
	elevatedForTest(t, true)
	if err := CanTrash(target, expectOf(t, target)); !errors.Is(err, ErrInsideSystem) {
		t.Errorf("CanTrash(%q) = %v, want ErrInsideSystem", target, err)
	}
}

// The OneDrive folder and the other known folders are protected as
// themselves; what is inside is not.
func TestCloudRootsProtected(t *testing.T) {
	for _, id := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_SkyDrive, windows.FOLDERID_SavedGames, windows.FOLDERID_Favorites,
		windows.FOLDERID_Links, windows.FOLDERID_Contacts,
	} {
		p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY)
		if err != nil {
			continue
		}
		if err := CheckSystem(p); !errors.Is(err, ErrSystemFolder) {
			t.Errorf("CheckSystem(%q) = %v, want ErrSystemFolder", p, err)
		}
		if err := CheckSystem(filepath.Join(p, "file.txt")); err != nil {
			t.Errorf("CheckSystem(inside %q) = %v, want nil", p, err)
		}
	}
	for _, root := range syncRoots() {
		if err := CheckSystem(root); !errors.Is(err, ErrSystemFolder) {
			t.Errorf("sync root %q: %v, want ErrSystemFolder", root, err)
		}
	}
}
