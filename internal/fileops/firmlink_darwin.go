package fileops

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// dataVolume is where macOS mounts the APFS volume with the user's data.
// Its folders that firmlinks expose on "/" (Users, Applications, Library,
// private…) are reachable under both names, and the rules about paths
// (system folders, profiles, the Trash, protected paths) are written for
// the firmlinked one.
const dataVolume = "/System/Volumes/Data"

// firmlinkTargets maps each firmlink's target, relative to dataVolume
// ("Users", "usr/local"), to the firmlink's path on "/" ("/Users").
var firmlinkTargets = sync.OnceValue(func() map[string]string {
	return readFirmlinks("/usr/share/firmlinks")
})

// readFirmlinks reads the firmlinks file (the path on "/", a tab, the
// target relative to the data volume, per line); the firmlinks of current
// macOS versions if it cannot be read.
func readFirmlinks(file string) map[string]string {
	out := map[string]string{}
	if f, err := os.Open(file); err == nil { //nolint:gosec // G304: a fixed system file
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 2 || !strings.HasPrefix(fields[0], "/") {
				continue
			}
			target := strings.Trim(strings.TrimPrefix(fields[1], dataVolume), "/")
			if target != "" {
				out[target] = filepath.Clean(fields[0])
			}
		}
		_ = f.Close()
	}
	if len(out) == 0 {
		for _, d := range []string{"Applications", "Library", "Users", "Volumes", "cores", "opt", "private", "usr/local"} {
			out[d] = "/" + d
		}
	}
	return out
}

// firmlinkAlias returns clean, a cleaned absolute path, by its firmlinked
// name if it lies on the data volume's mount point behind a firmlink
// (/System/Volumes/Data/Users/me → /Users/me), else "".
func firmlinkAlias(clean string) string {
	return firmlinkAliasIn(clean, firmlinkTargets())
}

func firmlinkAliasIn(clean string, targets map[string]string) string {
	if !within(clean, dataVolume) || sameName(clean, dataVolume) {
		return ""
	}
	rest := strings.TrimLeft(clean[len(dataVolume):], "/")
	// The longest target that rest lies in (usr/local before usr).
	best := ""
	for t := range targets {
		if len(t) > len(best) && within(rest, t) {
			best = t
		}
	}
	if best == "" {
		return ""
	}
	return targets[best] + rest[len(best):]
}
