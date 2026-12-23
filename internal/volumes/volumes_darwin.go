package volumes

import (
	"os"
	"path/filepath"
)

// List returns the root volume and everything mounted under /Volumes.
func List() []Volume {
	out := []Volume{statVolume("/", "")}
	entries, _ := os.ReadDir("/Volumes")
	for _, e := range entries {
		p := "/Volumes/" + e.Name()
		// The boot volume appears here as a symlink to "/".
		if target, err := filepath.EvalSymlinks(p); err == nil && target == "/" {
			continue
		}
		out = append(out, statVolume(p, ""))
	}
	return out
}
