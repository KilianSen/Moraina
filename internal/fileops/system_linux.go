package fileops

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// systemFolders are the system's own folders and the user's home, its
// configuration and data folders and the XDG user folders.
func systemFolders() []string {
	out := []string{
		"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/etc", "/var", "/home",
		"/boot", "/opt", "/root", "/srv", "/tmp", "/dev", "/proc", "/sys", "/run", "/snap",
		"/mnt", "/media", "/nix",
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return out
	}
	out = append(out, home, filepath.Join(home, ".config"), filepath.Join(home, ".local"),
		filepath.Join(home, ".local", "share"))
	for _, env := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		if d := os.Getenv(env); filepath.IsAbs(d) {
			out = append(out, d)
		}
	}
	return append(out, userDirs(home)...)
}

// userDirs are the XDG user folders (Desktop, Documents, Downloads…): as
// user-dirs.dirs sets them, else their usual places.
func userDirs(home string) []string {
	out := []string{}
	for _, d := range []string{"Desktop", "Documents", "Downloads", "Music", "Pictures", "Public", "Templates", "Videos"} {
		out = append(out, filepath.Join(home, d))
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(cfg) {
		cfg = filepath.Join(home, ".config")
	}
	f, err := os.Open(filepath.Join(cfg, "user-dirs.dirs")) //nolint:gosec // G304: the user's own XDG settings
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		key, val, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || !strings.HasPrefix(key, "XDG_") || !strings.HasSuffix(key, "_DIR") {
			continue
		}
		val = strings.Trim(val, `"`)
		if rest, ok := strings.CutPrefix(val, "$HOME"); ok {
			val = home + rest
		}
		if filepath.IsAbs(val) {
			out = append(out, val)
		}
	}
	return out
}

// profileParents is the folder of user homes.
func profileParents() []string { return []string{"/home"} }

// VolumeID identifies the file system path is on: its device number.
func VolumeID(path string) (string, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return "", err
	}
	return strconv.FormatUint(st.Dev, 10), nil
}

// systemContents: the GUI never runs as root here (elevate offers no
// relaunch), so the folders' permissions protect what is inside them.
func systemContents() []string { return nil }
