package fileops

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"moraina/internal/elevate"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// systemFolders are Windows' own folders and the current user's profile
// and known folders.
func systemFolders() []string {
	ids := []*windows.KNOWNFOLDERID{
		windows.FOLDERID_Windows, windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86,
		windows.FOLDERID_ProgramData, windows.FOLDERID_UserProfiles, windows.FOLDERID_Public,
		windows.FOLDERID_Profile, windows.FOLDERID_Desktop, windows.FOLDERID_Documents,
		windows.FOLDERID_Downloads, windows.FOLDERID_Pictures, windows.FOLDERID_Music,
		windows.FOLDERID_Videos, windows.FOLDERID_RoamingAppData, windows.FOLDERID_LocalAppData,
		windows.FOLDERID_LocalAppDataLow, windows.FOLDERID_SavedGames, windows.FOLDERID_Favorites,
		windows.FOLDERID_Links, windows.FOLDERID_Contacts,
		// The OneDrive folder: recycling it deletes it in the cloud and on
		// every other device too.
		windows.FOLDERID_SkyDrive,
	}
	out := make([]string, 0, len(ids)+16)
	for _, id := range ids {
		if p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY); err == nil {
			out = append(out, p)
		}
	}
	// AppData itself, above Roaming and Local.
	if p, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, windows.KF_FLAG_DONT_VERIFY); err == nil {
		out = append(out, filepath.Dir(p))
	}
	for _, env := range []string{
		"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
		"OneDrive", "OneDriveConsumer", "OneDriveCommercial",
	} {
		out = append(out, os.Getenv(env))
	}
	return append(out, syncRoots()...)
}

// syncRootManager lists the folders cloud storage providers (OneDrive,
// Dropbox, Google Drive, iCloud, Box…) keep in sync, registered with the
// Cloud Files API: under each provider's key, UserSyncRoots maps a user's
// SID to the folder.
const syncRootManager = `SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\SyncRootManager`

// syncRoots returns the current user's cloud sync roots (read only).
func syncRoots() []string {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil
	}
	sid := user.User.Sid.String()
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, syncRootManager, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer func() { _ = k.Close() }()
	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}
	var out []string
	for _, name := range names {
		if p := syncRoot(name, sid); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// syncRoot returns the folder of the provider key name for the user sid,
// "" if none.
func syncRoot(name, sid string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, syncRootManager+`\`+name+`\UserSyncRoots`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer func() { _ = k.Close() }()
	p, _, err := k.GetStringValue(sid)
	if err != nil {
		return ""
	}
	return p
}

// isElevated reports whether Moraina runs as administrator; tests replace it.
var isElevated = func() bool { return windows.GetCurrentProcessToken().IsElevated() }

// actingUser is the SID of the user Moraina acts for (see
// elevate.ActingUser); tests replace it.
var actingUser = elevate.ActingUser

// currentElevatedRules are the rules of an elevated Moraina (none
// unelevated, where the folders' permissions already refuse):
//   - Windows (with its Installer cache, WinSxS, System32…), Program
//     Files, Windows' and installers' data in ProgramData and the recovery
//     folder are refused, but what is inside Windows\Temp may go: the
//     classic cleanup target. The folder is found through the system, not
//     the environment, which the user may set for the elevated process.
//   - Other accounts' profiles: every folder in C:\Users but the profile
//     of the user Moraina acts for (Default, Public, All Users included),
//     and the profiles Windows lists elsewhere.
func currentElevatedRules() elevatedRules {
	if !isElevated() {
		return elevatedRules{}
	}
	var r elevatedRules
	for _, id := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_Windows, windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86,
	} {
		if p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY); err == nil {
			r.system = append(r.system, p)
		}
	}
	for _, env := range []string{"SystemRoot", "windir", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
		r.system = append(r.system, os.Getenv(env))
	}
	data := os.Getenv("ProgramData")
	if p, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, windows.KF_FLAG_DONT_VERIFY); err == nil {
		data = p
	}
	if data != "" {
		// Microsoft: Windows, Defender, the Start menu…; Package Cache:
		// installers kept to repair and uninstall programs.
		r.system = append(r.system, filepath.Join(data, "Microsoft"), filepath.Join(data, "Package Cache"))
	}
	if drive := os.Getenv("SystemDrive"); len(drive) == 2 && strings.HasSuffix(drive, ":") {
		r.system = append(r.system, drive+`\Recovery`)
	}
	if win, err := windows.GetSystemWindowsDirectory(); err == nil && win != "" {
		r.cleanable = append(r.cleanable, filepath.Join(win, "Temp"))
	}

	r.profileParents = profileParents()
	acting := actingUser()
	profiles := profileList()
	for sid, p := range profiles {
		if strings.EqualFold(sid, acting) {
			r.own = append(r.own, p)
		} else {
			r.others = append(r.others, p)
		}
	}
	if self := currentSID(); self != "" && strings.EqualFold(self, acting) {
		if p, err := windows.KnownFolderPath(windows.FOLDERID_Profile, windows.KF_FLAG_DONT_VERIFY); err == nil {
			r.own = append(r.own, p)
		}
	}
	return r.normalized()
}

// currentSID is the SID this process runs as, "" if unknown.
func currentSID() string {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return ""
	}
	return u.User.Sid.String()
}

// profileListKey lists the accounts' profiles: under each SID,
// ProfileImagePath is the folder.
const profileListKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList`

// profileList maps each SID in Windows' profile list to its profile folder
// (read only).
func profileList() map[string]string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, profileListKey, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer func() { _ = k.Close() }()
	sids, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}
	out := make(map[string]string, len(sids))
	for _, sid := range sids {
		if p := profileImagePath(sid); p != "" {
			out[sid] = p
		}
	}
	return out
}

// profileImagePath returns the profile folder of sid, "" if none.
func profileImagePath(sid string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, profileListKey+`\`+sid, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer func() { _ = k.Close() }()
	p, typ, err := k.GetStringValue("ProfileImagePath")
	if err != nil {
		return ""
	}
	if typ == registry.EXPAND_SZ {
		if x, err := registry.ExpandString(p); err == nil {
			p = x
		}
	}
	if !filepath.IsAbs(p) {
		return ""
	}
	return p
}

// profileParents is the folder of user profiles (C:\Users).
func profileParents() []string {
	p, err := windows.KnownFolderPath(windows.FOLDERID_UserProfiles, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return nil
	}
	return []string{p}
}

// VolumeID identifies the volume path is on: its serial number.
func VolumeID(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	if err := windows.GetVolumePathName(p, &buf[0], uint32(len(buf))); err != nil {
		return "", &fs.PathError{Op: "volume", Path: path, Err: err}
	}
	var serial uint32
	if err := windows.GetVolumeInformation(&buf[0], nil, 0, &serial, nil, nil, nil, 0); err != nil {
		return "", &fs.PathError{Op: "volume", Path: path, Err: err}
	}
	return fmt.Sprintf("%08X", serial), nil
}
