package fileops

import (
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// systemFolders are macOS's own folders and the user's home and known
// folders.
func systemFolders() []string {
	out := []string{
		"/System", "/Library", "/Applications", "/Users", "/private", "/usr", "/bin", "/sbin",
		"/etc", "/var", "/tmp", "/opt", "/cores", "/Volumes", "/Network",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, home)
		for _, d := range []string{"Library", "Desktop", "Documents", "Downloads", "Pictures", "Music", "Movies", "Public", "Applications"} {
			out = append(out, filepath.Join(home, d))
		}
	}
	return out
}

// profileParents is the folder of user homes.
func profileParents() []string { return []string{"/Users"} }

// VolumeID identifies the volume path is on: its device number.
func VolumeID(path string) (string, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return "", err
	}
	return strconv.FormatInt(int64(st.Dev), 10), nil
}

// systemContents: the GUI never runs as root here (elevate offers no
// relaunch), so the folders' permissions protect what is inside them.
func systemContents() []string { return nil }
