package volumes

import (
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// The list on this Mac: "/" first, with its file system and size, and only
// browsable mounts under /Volumes besides it. The data volume, Preboot,
// VM, Recovery and other hidden mounts stay out; the boot volume's link in
// /Volumes is not a second entry.
func TestListOnAMac(t *testing.T) {
	vols := List()
	if len(vols) == 0 || vols[0].Path != "/" {
		t.Fatalf("List() = %+v, want / first", vols)
	}
	root := vols[0]
	if root.FS == "" || !root.Available || root.Total <= 0 || root.Free < 0 || root.Free > root.Total {
		t.Errorf("/ = %+v", root)
	}
	var st unix.Statfs_t
	if err := unix.Statfs("/", &st); err == nil {
		if fs := unix.ByteSliceToString(st.Fstypename[:]); fs != root.FS {
			t.Errorf("/ FS = %q, statfs says %q", root.FS, fs)
		}
	}
	seen := map[string]bool{}
	for _, v := range vols[1:] {
		if !strings.HasPrefix(v.Path, "/Volumes/") {
			t.Errorf("listed %s, which is not under /Volumes", v.Path)
		}
		if seen[v.Path] {
			t.Errorf("%s listed twice", v.Path)
		}
		seen[v.Path] = true
		if err := unix.Statfs(v.Path, &st); err == nil && unix.ByteSliceToString(st.Mntonname[:]) != v.Path {
			t.Errorf("%s is not a mount point", v.Path)
		} else if err == nil && st.Flags&unix.MNT_DONTBROWSE != 0 {
			t.Errorf("%s is hidden from Finder (nobrowse) but listed", v.Path)
		}
		if v.Network != (st.Flags&unix.MNT_LOCAL == 0) && !networkFS[v.FS] {
			t.Errorf("%s: network %v, flags %#x", v.Path, v.Network, st.Flags)
		}
	}
}
