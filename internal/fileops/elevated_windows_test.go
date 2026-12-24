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
		if err := currentElevatedRules().check(p); err != nil {
			t.Errorf("unelevated: %q refused: %v", p, err)
		}
	}

	elevatedForTest(t, true)
	for _, p := range inside {
		if err := currentElevatedRules().check(p); !errors.Is(err, ErrInsideSystem) {
			t.Errorf("elevated: check(%q) = %v, want ErrInsideSystem", p, err)
		}
	}
	for _, p := range own {
		if err := currentElevatedRules().check(p); err != nil {
			t.Errorf("elevated: check(%q) = %v, want nil", p, err)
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

// actingForTest makes the elevated rules act for sid.
func actingForTest(t *testing.T, sid string) {
	t.Helper()
	old := actingUser
	actingUser = func() string { return sid }
	t.Cleanup(func() { actingUser = old })
}

// As administrator, what is inside Windows\Temp may go again, in any
// case and through 8.3-free names; the folder itself and the rest of
// Windows stay refused. Only paths are compared.
func TestElevatedWindowsTemp(t *testing.T) {
	win, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		t.Skip(err)
	}
	temp := filepath.Join(win, "Temp")
	elevatedForTest(t, true)
	r := currentElevatedRules()
	for _, p := range []string{
		filepath.Join(temp, "x.tmp"),
		strings.ToUpper(filepath.Join(temp, "sub", "y.log")),
		filepath.Join(temp, "MpCmdRun.log"),
	} {
		if err := r.check(p); err != nil {
			t.Errorf("check(%q) = %v, want nil", p, err)
		}
	}
	for _, p := range []string{
		temp, temp + `\`, strings.ToLower(temp),
		filepath.Join(win, "Temp2", "x"),
		filepath.Join(win, "SoftwareDistribution", "Download", "x"),
		filepath.Join(win, "Installer", "x.msi"),
		filepath.Join(win, "WinSxS", "Temp", "x"),
		filepath.Join(win, "System32", "Temp", "x"),
		filepath.Join(win, "Temp", "..", "System32", "x"),
	} {
		if err := r.check(p); !errors.Is(err, ErrInsideSystem) {
			t.Errorf("check(%q) = %v, want ErrInsideSystem", p, err)
		}
	}
}

// Through a junction, Windows\Temp itself is still refused. Nothing is
// moved.
func TestCanTrashWindowsTempThroughLink(t *testing.T) {
	win, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		t.Skip(err)
	}
	link := filepath.Join(t.TempDir(), "win")
	junction(t, link, win)
	target := filepath.Join(link, "Temp")
	if _, err := os.Lstat(target); err != nil {
		t.Skip(err)
	}
	elevatedForTest(t, true)
	if err := CanTrash(target, expectOf(t, target)); !errors.Is(err, ErrInsideSystem) {
		t.Errorf("CanTrash(%q) = %v, want ErrInsideSystem", target, err)
	}
}

// As administrator, the other profiles in C:\Users (Public, Default, All
// Users and other accounts') are refused; the acting user's own profile
// keeps the usual rules. Only paths are compared.
func TestElevatedOtherProfiles(t *testing.T) {
	users, err := windows.KnownFolderPath(windows.FOLDERID_UserProfiles, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		t.Skip(err)
	}
	profile, err := windows.KnownFolderPath(windows.FOLDERID_Profile, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		t.Skip(err)
	}
	others := []string{
		filepath.Join(users, "Public", "Documents", "x"),
		filepath.Join(users, "Default", "AppData", "Local", "Temp", "x"),
		filepath.Join(users, "All Users", "x"),
		filepath.Join(users, "someone-else-diskvis-test", "Downloads", "setup.exe"),
		strings.ToUpper(filepath.Join(users, "public", "x")),
	}

	elevatedForTest(t, false)
	for _, p := range others {
		if err := currentElevatedRules().check(p); err != nil {
			t.Errorf("unelevated: %q refused: %v", p, err)
		}
	}

	elevatedForTest(t, true)
	r := currentElevatedRules()
	for _, p := range others {
		if err := r.check(p); !errors.Is(err, ErrOtherUser) {
			t.Errorf("check(%q) = %v, want ErrOtherUser", p, err)
		}
	}
	for _, p := range []string{
		filepath.Join(profile, "Downloads", "setup.exe"),
		filepath.Join(profile, "AppData", "Local", "Temp", "x"),
	} {
		if err := r.check(p); err != nil {
			t.Errorf("check(%q) = %v, want nil", p, err)
		}
	}
	// The SYSTEM account's profile is in Windows' list outside C:\Users.
	if sys := profileImagePath("S-1-5-18"); sys != "" {
		if err := r.check(filepath.Join(sys, "x")); err == nil {
			t.Errorf("SYSTEM profile %q not refused", sys)
		}
	}

	// Elevated with another account's credentials, the launching user's
	// profile is the own one and this account's is another's.
	actingForTest(t, "S-1-5-21-1-2-3-4242")
	r = currentElevatedRules()
	if err := r.check(filepath.Join(profile, "Downloads", "setup.exe")); !errors.Is(err, ErrOtherUser) {
		t.Errorf("acting for another SID, own profile: %v, want ErrOtherUser", err)
	}
}

// Through a junction into another profile, CanTrash refuses as
// administrator. Nothing is moved.
func TestCanTrashOtherProfileThroughLink(t *testing.T) {
	public, err := windows.KnownFolderPath(windows.FOLDERID_Public, 0)
	if err != nil {
		t.Skip(err)
	}
	link := filepath.Join(t.TempDir(), "pub")
	junction(t, link, public)
	entries, err := os.ReadDir(link)
	if err != nil || len(entries) == 0 {
		t.Skip("nothing in Public")
	}
	target := filepath.Join(link, entries[0].Name())
	elevatedForTest(t, true)
	if err := CanTrash(target, expectOf(t, target)); !errors.Is(err, ErrOtherUser) {
		t.Errorf("CanTrash(%q) = %v, want ErrOtherUser", target, err)
	}
	elevatedForTest(t, false)
	if err := CanTrash(target, expectOf(t, target)); errors.Is(err, ErrOtherUser) {
		t.Errorf("unelevated CanTrash(%q) = %v", target, err)
	}
}
