package volumes

import (
	"strings"
	"testing"
)

func points(ms []MountInfo) string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.Point
	}
	return strings.Join(out, " ")
}

func TestParseMountInfo(t *testing.T) {
	in := "36 35 98:0 /mnt1 /mnt/with\\040space rw,noatime master:1 - ext3 /dev/root rw,errors=continue\n" +
		"garbage line\n" +
		"37 35 0:5 / /proc rw - proc proc rw\n"
	got := ParseMountInfo(strings.NewReader(in))
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	m := got[0]
	if m.Major != 98 || m.Minor != 0 || m.Root != "/mnt1" || m.Point != "/mnt/with space" || m.FSType != "ext3" || m.Source != "/dev/root" {
		t.Fatalf("got %+v", m)
	}
}

// A Docker container: "/" is an overlay, and files of the host are bind
// mounted over /etc/hosts and friends.
const dockerMountInfo = `500 450 0:50 / / rw,relatime master:200 - overlay overlay rw,lowerdir=/x
501 500 0:52 / /proc rw,nosuid - proc proc rw
502 500 0:53 / /dev rw,nosuid - tmpfs tmpfs rw
510 500 8:1 /var/lib/docker/containers/abc/resolv.conf /etc/resolv.conf rw - ext4 /dev/sda1 rw
511 500 8:1 /var/lib/docker/containers/abc/hostname /etc/hostname rw - ext4 /dev/sda1 rw
512 500 8:1 /var/lib/docker/containers/abc/hosts /etc/hosts rw - ext4 /dev/sda1 rw
513 500 8:1 /home/me/src /src rw - ext4 /dev/sda1 rw
`

func TestSelectMountsDocker(t *testing.T) {
	isDir := func(p string) bool { return !strings.HasPrefix(p, "/etc/") }
	got := selectMounts(ParseMountInfo(strings.NewReader(dockerMountInfo)), isDir)
	if p := points(got); p != "/ /src" {
		t.Fatalf("points = %q, want \"/ /src\"", p)
	}
	if got[0].FSType != "overlay" {
		t.Fatalf("root = %+v", got[0])
	}
}

// A desktop: btrfs subvolumes for / and /home, a bind mount of a folder
// of /home, the same disk mounted twice, a mount hidden by a later one,
// snaps, an NFS share and a FUSE overlay.
const desktopMountInfo = `20 1 0:30 /@ / rw - btrfs /dev/nvme0n1p2 rw,subvol=/@
21 20 0:30 /@home /home rw - btrfs /dev/nvme0n1p2 rw,subvol=/@home
22 21 0:30 /@home/me/data /srv/data rw - btrfs /dev/nvme0n1p2 rw
23 20 259:1 / /boot/efi rw - vfat /dev/nvme0n1p1 rw
24 20 8:17 / /mnt/disk rw - ext4 /dev/sdb1 rw
25 20 8:17 / /media/me/disk-again rw - ext4 /dev/sdb1 rw
26 20 8:33 / /mnt/usb rw - vfat /dev/sdc1 rw
27 20 8:49 / /mnt/usb rw - exfat /dev/sdd1 rw
28 20 7:1 / /snap/core/1 ro - squashfs /dev/loop1 ro
29 20 0:60 / /mnt/nas rw - nfs4 nas:/export rw
30 20 0:61 / /mnt/pool rw - fuse.mergerfs pool rw
31 20 0:62 / /run/user/1000/doc rw - fuse.portal portal rw
`

func TestSelectMountsDesktop(t *testing.T) {
	got := selectMounts(ParseMountInfo(strings.NewReader(desktopMountInfo)), func(string) bool { return true })
	want := "/ /home /mnt/disk /mnt/usb /mnt/nas /mnt/pool"
	if p := points(got); p != want {
		t.Fatalf("points = %q, want %q", p, want)
	}
	for _, m := range got {
		if m.Point == "/mnt/usb" && m.FSType != "exfat" {
			t.Fatalf("stacked mount: got %+v, want the last one", m)
		}
	}
}

func TestSelectMountsNoRootLine(t *testing.T) {
	got := selectMounts(nil, func(string) bool { return true })
	if len(got) != 1 || got[0].Point != "/" {
		t.Fatalf("got %+v, want /", got)
	}
}
