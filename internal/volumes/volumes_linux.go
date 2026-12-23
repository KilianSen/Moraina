package volumes

import (
	"bufio"
	"os"
	"strings"
)

// networkFS are filesystems served over the network. They are listed even
// though their source is not a /dev node, and marked as network volumes.
var networkFS = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true,
	"fuse.sshfs": true, "fuse.rclone": true, "davfs": true, "ceph": true,
	"glusterfs": true, "fuse.glusterfs": true,
}

// localFS are other filesystems worth scanning whose source is not a /dev
// node: ZFS datasets, FUSE-mounted NTFS/exFAT disks (fuseblk), and shares
// from a VM host or WSL (9p, virtiofs), which are local enough in practice.
var localFS = map[string]bool{"zfs": true, "fuseblk": true, "9p": true, "virtiofs": true}

// candidates returns the mounted real filesystems from /proc/self/mounts.
// Reading it never touches the filesystems themselves, so it cannot hang.
func candidates() []Volume {
	f, err := os.Open("/proc/self/mounts")
	if err != nil {
		return []Volume{mountVolume("/", "", false)}
	}
	defer func() { _ = f.Close() }()
	seen := map[string]bool{}
	var out []Volume
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		src, dir, fsType := fields[0], unescape(fields[1]), fields[2]
		isDevice := strings.HasPrefix(src, "/dev/")
		if fsType == "squashfs" || (!isDevice && !networkFS[fsType] && !localFS[fsType]) {
			continue
		}
		if seen[dir] || strings.HasPrefix(dir, "/snap/") || strings.HasPrefix(dir, "/boot/efi") {
			continue
		}
		seen[dir] = true
		out = append(out, mountVolume(dir, fsType, networkFS[fsType]))
	}
	if len(out) == 0 {
		out = append(out, mountVolume("/", "", false))
	}
	return out
}

// unescape decodes the octal escapes /proc/mounts uses for spaces and tabs.
func unescape(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}
