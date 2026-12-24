package scan

import (
	"os"

	"moraina/internal/volumes"
)

// pseudoMounts returns the mount points of kernel filesystems, read from
// the mount table, which unlike statfs never touches a mount (an autofs
// trigger or a dead network share).
func pseudoMounts() map[string]bool {
	out := map[string]bool{}
	for _, m := range mountInfo() {
		// A later mount on the same point hides the earlier one.
		out[m.Point] = volumes.PseudoFS[m.FSType]
	}
	return out
}

// bindMounts returns the mount points of bind mounts (see bindPoints).
func bindMounts() map[string]bool { return bindPoints(mountInfo()) }

func mountInfo() []volumes.MountInfo {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	return volumes.ParseMountInfo(f)
}
