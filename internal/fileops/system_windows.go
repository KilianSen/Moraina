package fileops

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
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
		windows.FOLDERID_LocalAppDataLow,
	}
	out := make([]string, 0, len(ids)+8)
	for _, id := range ids {
		if p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY); err == nil {
			out = append(out, p)
		}
	}
	// AppData itself, above Roaming and Local.
	if p, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, windows.KF_FLAG_DONT_VERIFY); err == nil {
		out = append(out, filepath.Dir(p))
	}
	for _, env := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		out = append(out, os.Getenv(env))
	}
	return out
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
