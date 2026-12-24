package elevate

import (
	"errors"
	"strings"
	"sync"
)

// The user an elevated instance acts for. When a user who is not an
// administrator relaunches Moraina as administrator, Windows asks for an
// administrator's credentials, and the new process runs as that other
// account: its Recycle Bin, its profile. The launching instance passes its
// own user (HandoffArgs) so that the elevated one can tell.
var launching struct {
	mu  sync.Mutex
	sid string
}

// Argument names of HandoffArgs.
const (
	ArgForUser   = "--for-user="
	ArgConfigDir = "--config-dir="
)

// HandoffArgs are the arguments that tell an elevated instance which user
// launched it and where that user's config folder is (configDir, "" to
// leave it out).
func HandoffArgs(configDir string) []string {
	var out []string
	if u := CurrentUser(); u != "" {
		out = append(out, ArgForUser+u)
	}
	if configDir != "" {
		out = append(out, ArgConfigDir+configDir)
	}
	return out
}

// ParseHandoff finds the HandoffArgs in args.
func ParseHandoff(args []string) (forUser, configDir string) {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, ArgForUser); ok {
			forUser = v
		} else if v, ok := strings.CutPrefix(a, ArgConfigDir); ok {
			configDir = v
		}
	}
	return forUser, configDir
}

// SetLaunchingUser records the user (a Windows SID, a Unix uid) that
// launched this elevated instance.
func SetLaunchingUser(user string) {
	launching.mu.Lock()
	launching.sid = user
	launching.mu.Unlock()
}

// LaunchingUser returns the user recorded by SetLaunchingUser, "" if none
// (a normal instance, or an elevated one started without --for-user).
func LaunchingUser() string {
	launching.mu.Lock()
	defer launching.mu.Unlock()
	return launching.sid
}

// ActingUser is the user this instance acts for: the one who launched it
// if known (an elevated instance may run as another account), else the
// user it runs as.
func ActingUser() string {
	if u := LaunchingUser(); u != "" {
		return u
	}
	return CurrentUser()
}

// ForeignUser reports whether this process runs as another user than the
// one who launched it (SetLaunchingUser): elevated with another
// administrator's credentials. False if the launching user is unknown.
func ForeignUser() bool {
	launching.mu.Lock()
	sid := launching.sid
	launching.mu.Unlock()
	cur := CurrentUser()
	return sid != "" && cur != "" && !strings.EqualFold(sid, cur)
}

// ErrForeignUser refuses moving to the trash in an instance that runs as
// another user than the one who launched it.
var ErrForeignUser = errors.New("Moraina runs as administrator under another account than yours, " + //nolint:staticcheck // ST1005: shown to the user, starts with the product name
	"so items would go to that account's Recycle Bin, not yours; moving to the trash is turned off. " +
	"Reveal the item and delete it in Explorer, or rescan without administrator rights")

// CheckTrash returns ErrForeignUser if moving to the trash must be refused.
func CheckTrash() error {
	if ForeignUser() {
		return ErrForeignUser
	}
	return nil
}
