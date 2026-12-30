package drive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"moraina/internal/volumes"
)

func TestOfRoot(t *testing.T) {
	info, err := Of("/")
	if err != nil {
		// Containers and some CI runners have no block device behind "/".
		t.Skipf("Of(/): %v", err)
	}
	t.Logf("/: %+v trim supported %v", info, deref(info.TrimSupported))
	if info.Device == "" {
		t.Error("no device")
	}
}

func deref(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}

// fakeSysfs builds a tree like /sys: devices below sys/devices, and
// sys/dev/block/MAJ:MIN links to them, and points sysBlock at it.
type fakeSysfs struct {
	t    *testing.T
	root string
}

func newFakeSysfs(t *testing.T) *fakeSysfs {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dev", "block"), 0o750); err != nil {
		t.Fatal(err)
	}
	old := sysBlock
	sysBlock = filepath.Join(root, "dev", "block")
	t.Cleanup(func() { sysBlock = old })
	return &fakeSysfs{t: t, root: root}
}

// file writes a sysfs attribute below the devices tree.
func (f *fakeSysfs) file(rel, content string) {
	f.t.Helper()
	p := filepath.Join(f.root, "devices", rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content+"\n"), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// link makes a relative symlink at rel (below the devices tree, or below
// dev/block when rel is a MAJ:MIN) pointing at the device directory dst.
func (f *fakeSysfs) link(rel, dst string) {
	f.t.Helper()
	at := filepath.Join(f.root, "devices", rel)
	if filepath.Dir(rel) == "." {
		at = filepath.Join(f.root, "dev", "block", rel)
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o750); err != nil {
		f.t.Fatal(err)
	}
	target, err := filepath.Rel(filepath.Dir(at), filepath.Join(f.root, "devices", dst))
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(target, at); err != nil {
		f.t.Fatal(err)
	}
}

// sataDisk adds sda (a rotating SATA disk with TRIM off) and its
// partitions sda1 (8:1) and sda2 (8:2).
func (f *fakeSysfs) sataDisk() {
	sda := "pci0000:00/0000:00:17.0/ata1/host0/target0:0:0/0:0:0:0/block/sda"
	f.file(sda+"/queue/rotational", "1")
	f.file(sda+"/queue/discard_max_bytes", "0")
	f.file(sda+"/removable", "0")
	f.file(sda+"/device/vendor", "ATA     ")
	f.file(sda+"/device/model", "WDC WD40EFRX-68N")
	f.file(sda+"/sda1/partition", "1")
	f.file(sda+"/sda2/partition", "2")
	f.link("8:0", sda)
	f.link("8:1", sda+"/sda1")
	f.link("8:2", sda+"/sda2")
}

func TestFromSysfsSATAPartition(t *testing.T) {
	f := newFakeSysfs(t)
	f.sataDisk()
	for _, dev := range [][2]uint32{{8, 0}, {8, 1}} {
		info, err := fromSysfs(dev[0], dev[1])
		if err != nil {
			t.Fatalf("%v: %v", dev, err)
		}
		if info.Device != "/dev/sda" || info.Kind != KindHDD || info.Bus != "SATA" ||
			info.Model != "ATA WDC WD40EFRX-68N" || info.Removable {
			t.Errorf("%v: %+v", dev, info)
		}
		if info.TrimSupported == nil || *info.TrimSupported {
			t.Errorf("%v: trim %v, want false", dev, deref(info.TrimSupported))
		}
	}
}

func TestFromSysfsNVMe(t *testing.T) {
	f := newFakeSysfs(t)
	ctrl := "pci0000:00/0000:00:1d.0/0000:3d:00.0/nvme/nvme0"
	ns := ctrl + "/nvme0n1"
	f.file(ns+"/queue/rotational", "0")
	f.file(ns+"/queue/discard_max_bytes", "2199023255040")
	f.file(ns+"/removable", "0")
	f.file(ctrl+"/model", "Samsung SSD 990 PRO 2TB                 ")
	f.link(ns+"/device", ctrl) // the namespace's device is its controller
	f.file(ns+"/nvme0n1p2/partition", "2")
	f.link("259:2", ns+"/nvme0n1p2")

	info, err := fromSysfs(259, 2)
	if err != nil {
		t.Fatal(err)
	}
	if info.Device != "/dev/nvme0n1" || info.Kind != KindSSD || info.Bus != "NVMe" || info.Model != "Samsung SSD 990 PRO 2TB" {
		t.Errorf("%+v", info)
	}
	if info.TrimSupported == nil || !*info.TrimSupported {
		t.Errorf("trim %v, want true", deref(info.TrimSupported))
	}
}

func TestFromSysfsDeviceMapper(t *testing.T) {
	f := newFakeSysfs(t)
	f.sataDisk()
	// dm-1 (LVM on LUKS) is built on dm-0, which is built on sda2.
	sda2 := "pci0000:00/0000:00:17.0/ata1/host0/target0:0:0/0:0:0:0/block/sda/sda2"
	f.file("virtual/block/dm-0/queue/rotational", "1")
	f.link("virtual/block/dm-0/slaves/sda2", sda2)
	f.file("virtual/block/dm-1/queue/rotational", "1")
	f.link("virtual/block/dm-1/slaves/dm-0", "virtual/block/dm-0")
	f.link("253:1", "virtual/block/dm-1")

	info, err := fromSysfs(253, 1)
	if err != nil {
		t.Fatal(err)
	}
	if info.Device != "/dev/sda" || info.Kind != KindHDD || info.Bus != "SATA" {
		t.Errorf("%+v", info)
	}
}

func TestFromSysfsUnknown(t *testing.T) {
	f := newFakeSysfs(t)
	// A virtual disk without queue attributes: the kind stays unknown.
	f.file("LNXSYSTM:00/LNXSYBUS:00/ACPI0004:00/MSFT1000:00/guid/host0/target0:0:0/0:0:0:6/block/sdg/removable", "0")
	f.link("8:96", "LNXSYSTM:00/LNXSYBUS:00/ACPI0004:00/MSFT1000:00/guid/host0/target0:0:0/0:0:0:6/block/sdg")
	info, err := fromSysfs(8, 96)
	if err != nil {
		t.Fatal(err)
	}
	if info.Device != "/dev/sdg" || info.Kind != KindUnknown || info.Bus != "Virtual" || info.TrimSupported != nil {
		t.Errorf("%+v", info)
	}
	if _, err := fromSysfs(1, 2); err == nil {
		t.Error("missing device: no error")
	}
}

// TestFromSysfsDiscardsBlocked: LUKS (dm-0) opened without discards on
// an NVMe disk that takes them: TRIM does not reach the disk, and the
// layer that stops it is named.
func TestFromSysfsDiscardsBlocked(t *testing.T) {
	f := newFakeSysfs(t)
	ns := "pci0000:00/0000:00:1d.0/0000:3d:00.0/nvme/nvme0/nvme0n1"
	f.file(ns+"/queue/rotational", "0")
	f.file(ns+"/queue/discard_max_bytes", "2199023255040")
	f.file(ns+"/nvme0n1p2/partition", "2")
	f.file("virtual/block/dm-0/queue/rotational", "0")
	f.file("virtual/block/dm-0/queue/discard_max_bytes", "0")
	f.file("virtual/block/dm-0/dm/name", "cryptroot")
	f.link("virtual/block/dm-0/slaves/nvme0n1p2", ns+"/nvme0n1p2")
	f.link("253:0", "virtual/block/dm-0")
	f.link("259:2", ns+"/nvme0n1p2")

	info, err := fromSysfs(253, 0)
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != KindSSD || info.TrimLayer != "dm-0 (cryptroot)" || info.TrimSupported == nil || !*info.TrimSupported {
		t.Errorf("%+v trim %v", info, deref(info.TrimSupported))
	}
	// With discards allowed, nothing blocks TRIM.
	f.file("virtual/block/dm-0/queue/discard_max_bytes", "4294966784")
	if info, _ := fromSysfs(253, 0); info.TrimLayer != "" {
		t.Errorf("discards allowed: layer %q", info.TrimLayer)
	}
	// The partition itself: no layer.
	if info, _ := fromSysfs(259, 2); info.TrimLayer != "" {
		t.Errorf("partition: layer %q", info.TrimLayer)
	}
}

// Of mounts stacked on one point the last is the one visible.
func TestSourceOfStackedMounts(t *testing.T) {
	mounts := volumes.ParseMountInfo(strings.NewReader(
		"22 1 8:2 / / rw - ext4 /dev/sda2 rw\n" +
			"30 22 8:17 / /mnt/data rw - btrfs /dev/sdb1 rw\n" +
			"31 30 8:33 / /mnt/data rw - btrfs /dev/sdc1 rw\n" +
			"32 22 8:49 / /mnt/database rw - ext4 /dev/sdd1 rw\n"))
	for path, want := range map[string]string{
		"/mnt/data":       "/dev/sdc1",
		"/mnt/data/x/y":   "/dev/sdc1",
		"/mnt/database/x": "/dev/sdd1",
		"/home/u":         "/dev/sda2",
		"/":               "/dev/sda2",
	} {
		if got := sourceOf(path, mounts); got != want {
			t.Errorf("sourceOf(%q) = %q, want %q", path, got, want)
		}
	}
}

// An md RAID 1 on two partitions: the disks of both are its members.
func TestStackedMembers(t *testing.T) {
	f := newFakeSysfs(t)
	f.file("pci/ata1/block/sda/queue/rotational", "1")
	f.file("pci/ata1/block/sda/device/model", "WDC WD40EFRX")
	f.file("pci/ata1/block/sda/sda1/partition", "1")
	f.file("pci/ata2/block/sdb/queue/rotational", "1")
	f.file("pci/ata2/block/sdb/device/model", "ST4000VN008")
	f.file("pci/ata2/block/sdb/sdb1/partition", "1")
	f.file("virtual/block/md0/md/level", "raid1")
	f.link("virtual/block/md0/slaves/sda1", "pci/ata1/block/sda/sda1")
	f.link("virtual/block/md0/slaves/sdb1", "pci/ata2/block/sdb/sdb1")
	f.link("9:0", "virtual/block/md0")
	info, err := fromSysfs(9, 0)
	if err != nil {
		t.Fatal(err)
	}
	if info.Device != "/dev/sda" || info.Array != "md0 (raid1)" || len(info.Members) != 2 ||
		info.Members[0].Device != "/dev/sda" || info.Members[1].Device != "/dev/sdb" ||
		info.Members[1].Model != "ST4000VN008" || info.Members[1].Kind != KindHDD || info.Members[1].Bus != "SATA" {
		t.Errorf("got %+v", info)
	}
	// A plain disk has no members.
	f.link("8:0", "pci/ata1/block/sda")
	if info, _ := fromSysfs(8, 0); len(info.Members) != 0 || info.Array != "" {
		t.Errorf("plain disk: %+v", info)
	}
}
