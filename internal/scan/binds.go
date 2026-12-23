package scan

import (
	"path"

	"diskvis/internal/volumes"
)

// bindPoints returns the mount points (from mountinfo, in mount order)
// that show a part of a filesystem already mounted elsewhere: bind mounts,
// whose files have the device of their source, so that crossing them is
// not noticed and their data would be counted twice when the source is
// scanned too. A mount is such a view when an earlier mount of the same
// device mounts a directory that contains its root, or one inside it.
// (btrfs subvolumes share a device in mountinfo, but their roots, /@ and
// /@home, do not overlap.) A later mount on the same point hides the
// earlier one.
func bindPoints(mounts []volumes.MountInfo) map[string]bool {
	type dev struct{ major, minor uint64 }
	roots := map[dev][]string{}
	var out map[string]bool
	for _, m := range mounts {
		d := dev{m.Major, m.Minor}
		bind := false
		for _, r := range roots[d] {
			if inPath(r, m.Root) || inPath(m.Root, r) {
				bind = true
				break
			}
		}
		roots[d] = append(roots[d], m.Root)
		switch {
		case bind:
			if out == nil {
				out = map[string]bool{}
			}
			out[m.Point] = true
		case out[m.Point]:
			delete(out, m.Point)
		}
	}
	return out
}

// inPath reports whether the slash-separated path p is root or below it.
func inPath(root, p string) bool {
	root, p = path.Clean(root), path.Clean(p)
	return root == "/" || p == root || len(p) > len(root) && p[:len(root)] == root && p[len(root)] == '/'
}
