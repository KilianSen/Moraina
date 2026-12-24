//go:build linux || darwin

package fileops

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"

	"moraina/internal/elevate"

	"golang.org/x/sys/unix"
)

// isRoot reports whether Moraina runs as root; tests replace it.
var isRoot = func() bool { return os.Geteuid() == 0 }

// actingUser is the uid of the user Moraina acts for; tests replace it.
// Moraina never relaunches itself as root here (elevate offers a command
// to run in a terminal instead), but nothing stops someone starting it
// with sudo or pkexec: then the user who did is the one sudo or pkexec
// names.
var actingUser = func() string {
	if u := elevate.LaunchingUser(); u != "" {
		return u
	}
	for _, env := range []string{"SUDO_UID", "PKEXEC_UID"} {
		if v := os.Getenv(env); v != "" {
			if _, err := strconv.ParseUint(v, 10, 32); err == nil {
				return v
			}
		}
	}
	return strconv.Itoa(os.Getuid())
}

// currentElevatedRules are the rules of a Moraina running as root (none
// otherwise, where permissions refuse): nothing inside another user's
// home folder in /home (/Users) may go; the acting user's own home keeps
// the usual rules. The system's folders are not refused as a whole here
// (root may clean /var/cache, /tmp…); CheckSystem still protects the
// folders themselves.
func currentElevatedRules() elevatedRules {
	if !isRoot() {
		return elevatedRules{}
	}
	r := elevatedRules{profileParents: profileParents()}
	uid := actingUser()
	if u, err := user.LookupId(uid); err == nil && u.HomeDir != "" {
		r.own = append(r.own, u.HomeDir)
		return r
	}
	// Without cgo, macOS's users are not in /etc/passwd: take the home
	// folders the user owns.
	r.own = append(r.own, ownedHomes(r.profileParents, uid)...)
	return r
}

// ownedHomes returns the folders in parents owned by uid.
func ownedHomes(parents []string, uid string) []string {
	id, err := strconv.ParseUint(uid, 10, 32)
	if err != nil || id == 0 {
		return nil
	}
	var out []string
	for _, parent := range parents {
		entries, _ := os.ReadDir(parent)
		for _, e := range entries {
			p := filepath.Join(parent, e.Name())
			var st unix.Stat_t
			if e.IsDir() && unix.Lstat(p, &st) == nil && uint64(st.Uid) == id {
				out = append(out, p)
			}
		}
	}
	return out
}
