package volumes

import (
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// networkFS are the Fstypename values of macOS network filesystems.
var networkFS = map[string]bool{"smbfs": true, "nfs": true, "afpfs": true, "webdav": true, "ftp": true, "cifs": true}

// candidates returns the root volume and the browsable volumes mounted
// under /Volumes, as Finder shows them.
//
// getfsstat with MNT_NOWAIT returns the kernel's cached mount table
// without asking each filesystem, so an unreachable share cannot block it;
// the fresh size query happens later, with a timeout.
//
// Since Catalina "/" is the read-only system volume, and user data lives
// on the APFS data volume at /System/Volumes/Data, joined to "/" through
// firmlinks (/Users, /Applications, …). The scanner counts that volume as
// part of "/", so it is not listed separately: it would be the same data
// twice. The other /System/Volumes/* mounts (VM, Preboot, Update, …) are
// MNT_DONTBROWSE and not under /Volumes, and the boot volume's entry in
// /Volumes is a symlink to "/", not a mount, so neither shows up here.
func candidates() []Volume {
	root := mountVolume("/", "", false)
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil || n == 0 {
		return []Volume{root}
	}
	buf := make([]unix.Statfs_t, n)
	n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT)
	if err != nil {
		return []Volume{root}
	}
	out := []Volume{root}
	for i := range buf[:n] {
		st := &buf[i]
		dir := unix.ByteSliceToString(st.Mntonname[:])
		fsType := unix.ByteSliceToString(st.Fstypename[:])
		// Without MNT_LOCAL the kernel considers the mount remote; this also
		// covers FUSE network filesystems such as sshfs.
		network := networkFS[fsType] || st.Flags&unix.MNT_LOCAL == 0
		switch {
		case dir == "/":
			out[0].FS = fsType
		case strings.HasPrefix(dir, "/Volumes/") && st.Flags&unix.MNT_DONTBROWSE == 0:
			out = append(out, mountVolume(dir, fsType, network))
		}
	}
	return out
}

// blockSize returns the unit of the block counts.
func blockSize(st *syscall.Statfs_t) uint64 { return uint64(st.Bsize) }
