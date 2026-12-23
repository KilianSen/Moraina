package volumes

import (
	"bufio"
	"io"
	"strconv"
	"strings"
)

// MountInfo is one mount from /proc/self/mountinfo.
type MountInfo struct {
	Major, Minor uint64 // the device of the mounted filesystem
	// Root is the directory of that filesystem mounted at Point: "/" for a
	// whole filesystem, something else for a bind mount of a subtree (or a
	// file) or a btrfs subvolume.
	Root   string
	Point  string
	FSType string
	Source string
}

// ParseMountInfo reads the format of /proc/<pid>/mountinfo, e.g.
//
//	36 35 98:0 /mnt1 /mnt/parent rw,noatime master:1 - ext3 /dev/root rw
//
// Lines it does not understand are skipped.
func ParseMountInfo(r io.Reader) []MountInfo {
	var out []MountInfo
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		sep := -1
		for i := 6; i < len(fields); i++ {
			if fields[i] == "-" {
				sep = i
				break
			}
		}
		if sep < 0 || len(fields) < sep+3 {
			continue
		}
		major, minor, ok := strings.Cut(fields[2], ":")
		if !ok {
			continue
		}
		maj, err1 := strconv.ParseUint(major, 10, 32)
		lmin, err2 := strconv.ParseUint(minor, 10, 32)
		if err1 != nil || err2 != nil {
			continue
		}
		out = append(out, MountInfo{
			Major: maj, Minor: lmin,
			Root:   unescape(fields[3]),
			Point:  unescape(fields[4]),
			FSType: fields[sep+1],
			Source: unescape(fields[sep+2]),
		})
	}
	return out
}

// PseudoFS are kernel and virtual filesystems with nothing worth scanning,
// whose files may claim absurd sizes (/proc/kcore: 128 TiB) or hang or
// trigger mounts when read (autofs, the document portal).
var PseudoFS = map[string]bool{
	"proc": true, "sysfs": true, "devtmpfs": true, "devpts": true, "debugfs": true,
	"tracefs": true, "securityfs": true, "cgroup": true, "cgroup2": true, "pstore": true,
	"bpf": true, "configfs": true, "fusectl": true, "mqueue": true, "hugetlbfs": true,
	"binfmt_misc": true, "autofs": true, "efivarfs": true, "selinuxfs": true, "nsfs": true,
	"rpc_pipefs": true, "nfsd": true, "fuse.portal": true, "fuse.gvfsd-fuse": true,
	"devfs": true, // macOS
}

// unescape decodes the octal escapes /proc/mounts and mountinfo use for
// spaces, tabs, newlines and backslashes.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

// linuxNetworkFS are filesystems served over the network. They are listed
// even though their source is not a /dev node, and marked as network
// volumes.
var linuxNetworkFS = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true,
	"fuse.sshfs": true, "fuse.rclone": true, "davfs": true, "ceph": true,
	"glusterfs": true, "fuse.glusterfs": true, "fuse.s3fs": true, "fuse.gcsfuse": true,
	"afs": true, "lustre": true,
}

// linuxLocalFS are other filesystems worth scanning whose source is not a
// /dev node: ZFS datasets, FUSE-mounted NTFS/exFAT disks (fuseblk), FUSE
// overlays of local disks, and shares from a VM host or WSL (9p, virtiofs,
// drvfs), which are local enough in practice.
var linuxLocalFS = map[string]bool{
	"zfs": true, "fuseblk": true, "9p": true, "virtiofs": true, "drvfs": true,
	"fuse.mergerfs": true, "fuse.gocryptfs": true, "fuse.bindfs": true,
}

// selectMounts picks the mounts worth offering for a scan from the mount
// table, in its order, "/" first:
//
//   - of mounts stacked on the same point only the last one is visible;
//   - pseudo filesystems, snaps (squashfs) and the EFI partition are left out;
//   - a mount of a subtree of a filesystem that is mounted elsewhere too,
//     with a root above it, is the same data twice (bind mounts); a file
//     bind mount (Docker's /etc/hosts) is no volume at all;
//   - of mounts of the same root of one filesystem the shortest path wins;
//   - "/" is always offered.
//
// Mounts of different roots of one filesystem, such as btrfs subvolumes
// for / and /home, are all kept: neither contains the other. isDir is only
// asked about local mounts, since a dead network share could hang it.
func selectMounts(mounts []MountInfo, isDir func(string) bool) []MountInfo {
	last := map[string]int{}
	for i, m := range mounts {
		last[m.Point] = i
	}
	var root *MountInfo
	var cands []MountInfo
	for i, m := range mounts {
		if last[m.Point] != i {
			continue // hidden by a later mount on the same point
		}
		if m.Point == "/" {
			root = &mounts[i]
			continue
		}
		device := strings.HasPrefix(m.Source, "/dev/")
		switch {
		case m.FSType == "squashfs" || PseudoFS[m.FSType]:
		case !device && !linuxNetworkFS[m.FSType] && !linuxLocalFS[m.FSType]:
		case strings.HasPrefix(m.Point, "/snap/") || strings.HasPrefix(m.Point, "/boot/efi"):
		case m.Root != "/" && !linuxNetworkFS[m.FSType] && !isDir(m.Point):
		default:
			cands = append(cands, m)
		}
	}
	out := make([]MountInfo, 0, len(cands)+1)
	if root != nil {
		out = append(out, *root)
	} else {
		out = append(out, MountInfo{Root: "/", Point: "/"})
	}
	for i, m := range cands {
		if !shadowed(m, i, cands, out[0]) {
			out = append(out, m)
		}
	}
	return out
}

// shadowed reports whether cands[i] shows data that another kept mount of
// the same filesystem shows too.
func shadowed(m MountInfo, i int, cands []MountInfo, root MountInfo) bool {
	covers := func(o MountInfo) bool {
		return o.Major == m.Major && o.Minor == m.Minor && under(m.Root, o.Root)
	}
	if root.FSType != "" && covers(root) {
		return true
	}
	for j, o := range cands {
		if j == i || !covers(o) {
			continue
		}
		if o.Root != m.Root {
			return true // m is a subtree of o
		}
		if len(o.Point) < len(m.Point) || len(o.Point) == len(m.Point) && j < i {
			return true // the same root: the shortest path wins
		}
	}
	return false
}

// under reports whether path is dir or lies below it.
func under(path, dir string) bool {
	return dir == "/" || path == dir || strings.HasPrefix(path, dir+"/")
}
