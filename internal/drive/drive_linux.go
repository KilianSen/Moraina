package drive

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"moraina/internal/volumes"

	"golang.org/x/sys/unix"
)

// sysBlock is where sysfs lists block devices by major:minor; a variable
// for the tests.
var sysBlock = "/sys/dev/block"

func query(path string) (Info, error) {
	maj, minor, err := deviceOf(path)
	if err != nil {
		return Info{Kind: KindUnknown}, err
	}
	return fromSysfs(maj, minor)
}

// deviceOf returns the block device the filesystem at path is on. Btrfs
// (and other filesystems with several devices) give their files an
// anonymous device number (major 0); the mount's source device is asked
// instead.
func deviceOf(path string) (uint32, uint32, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return 0, 0, err
	}
	// Dev and Rdev are 32 bits wide on some architectures (mips).
	maj, minor := unix.Major(uint64(st.Dev)), unix.Minor(uint64(st.Dev)) //nolint:unconvert // uint32 on mips
	if maj != 0 {
		return maj, minor, nil
	}
	src := mountSource(path)
	if !strings.HasPrefix(src, "/dev/") {
		return 0, 0, fmt.Errorf("%s is not on a block device", path)
	}
	if err := unix.Stat(src, &st); err != nil {
		return 0, 0, err
	}
	return unix.Major(uint64(st.Rdev)), unix.Minor(uint64(st.Rdev)), nil //nolint:unconvert // uint32 on mips
}

// mountSource returns the source of the mount path is in.
func mountSource(path string) string {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return sourceOf(abs, volumes.ParseMountInfo(f))
}

// sourceOf returns the source of the mount the absolute path abs is in:
// the one with the longest mount point that contains it and, of mounts
// stacked on that point, the last, which hides the ones below it.
func sourceOf(abs string, mounts []volumes.MountInfo) string {
	best, src := -1, ""
	for _, m := range mounts {
		if (abs == m.Point || strings.HasPrefix(abs, strings.TrimSuffix(m.Point, "/")+"/")) && len(m.Point) >= best {
			best, src = len(m.Point), m.Source
		}
	}
	return src
}

// fromSysfs describes the disk behind the block device maj:minor. A
// partition is described by its disk; a device mapper or md device (LVM,
// LUKS, RAID) by the first device it is built on.
func fromSysfs(maj, minor uint32) (Info, error) {
	dir, err := filepath.EvalSymlinks(filepath.Join(sysBlock, fmt.Sprintf("%d:%d", maj, minor)))
	if err != nil {
		return Info{Kind: KindUnknown}, err
	}
	top := dir
	info := describeDisk(diskDir(dir))
	if info.TrimSupported != nil && *info.TrimSupported {
		info.TrimLayer = trimLayer(top)
	}
	if disks := leafDisks(top); len(disks) > 1 {
		info.Array = arrayName(top)
		for _, d := range disks {
			info.Members = append(info.Members, describeDisk(d))
		}
	}
	return info, nil
}

// describeDisk describes the disk whose sysfs directory is dir.
func describeDisk(dir string) Info {
	info := Info{Kind: KindUnknown}
	info.Device = "/dev/" + filepath.Base(dir)
	switch readSys(dir, "queue/rotational") {
	case "1":
		info.Kind = KindHDD
	case "0":
		info.Kind = KindSSD
	}
	if v := readSys(dir, "queue/discard_max_bytes"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err == nil {
			info.TrimSupported = new(n > 0)
		}
	}
	info.Removable = readSys(dir, "removable") == "1"
	vendor := readSys(dir, "device/vendor")
	model := readSys(dir, "device/model")
	info.Model = strings.Join(strings.Fields(vendor+" "+model), " ")
	info.Bus = busOf(dir)
	return info
}

// leafDisks returns the disks (their sysfs directories) a stacked device
// is built on, each once, in the order sysfs lists them: an md RAID's
// members, the physical volumes below an LVM volume. A partition stands
// for its disk. A device on a single disk gives that one disk.
func leafDisks(top string) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 8 || len(out) >= 64 {
			return
		}
		if _, err := os.Stat(filepath.Join(dir, "partition")); err == nil {
			dir = filepath.Dir(dir)
		}
		slaves, err := os.ReadDir(filepath.Join(dir, "slaves"))
		if err != nil || len(slaves) == 0 {
			if !seen[dir] {
				seen[dir] = true
				out = append(out, dir)
			}
			return
		}
		for _, sl := range slaves {
			next, err := filepath.EvalSymlinks(filepath.Join(dir, "slaves", sl.Name()))
			if err == nil {
				walk(next, depth+1)
			}
		}
	}
	walk(top, 0)
	return out
}

// arrayName names a stacked device for the user: md0, or a device mapper
// target by its name ("vg0-root").
func arrayName(dir string) string {
	if _, err := os.Stat(filepath.Join(dir, "partition")); err == nil {
		dir = filepath.Dir(dir)
	}
	if dm := readSys(dir, "dm/name"); dm != "" {
		return dm
	}
	if level := readSys(dir, "md/level"); level != "" {
		return filepath.Base(dir) + " (" + level + ")"
	}
	return filepath.Base(dir)
}

// trimLayer returns the first device from top down to the disk that does
// not pass discards on (discard_max_bytes 0): a LUKS mapping opened
// without allow-discards, say. Partitions share their disk's queue and
// are skipped. "" when every layer passes them, or when there is no layer
// above the disk.
func trimLayer(top string) string {
	dir := top
	for range 8 {
		if _, err := os.Stat(filepath.Join(dir, "partition")); err == nil {
			return "" // the partition of the disk: below every layer
		}
		slaves, err := os.ReadDir(filepath.Join(dir, "slaves"))
		if err != nil || len(slaves) == 0 {
			return "" // the disk
		}
		if readSys(dir, "queue/discard_max_bytes") == "0" {
			name := filepath.Base(dir)
			if dm := readSys(dir, "dm/name"); dm != "" {
				name += " (" + dm + ")"
			}
			return name
		}
		next, err := filepath.EvalSymlinks(filepath.Join(dir, "slaves", slaves[0].Name()))
		if err != nil {
			return ""
		}
		dir = next
	}
	return ""
}

// diskDir walks from a partition to its disk and from a stacked device to
// the first device below it, at most a few levels deep.
func diskDir(dir string) string {
	for range 8 {
		if _, err := os.Stat(filepath.Join(dir, "partition")); err == nil {
			dir = filepath.Dir(dir)
			continue
		}
		slaves, err := os.ReadDir(filepath.Join(dir, "slaves"))
		if err != nil || len(slaves) == 0 {
			return dir
		}
		next, err := filepath.EvalSymlinks(filepath.Join(dir, "slaves", slaves[0].Name()))
		if err != nil {
			return dir
		}
		dir = next
	}
	return dir
}

// busOf guesses the bus from where the device sits in the sysfs tree.
func busOf(dir string) string {
	switch name := filepath.Base(dir); {
	case strings.HasPrefix(name, "nvme"):
		return "NVMe"
	case strings.HasPrefix(name, "mmcblk"):
		return "SD"
	case strings.HasPrefix(name, "vd"), strings.HasPrefix(name, "xvd"):
		return "Virtual"
	case strings.HasPrefix(name, "md"):
		return "RAID"
	}
	switch {
	case strings.Contains(dir, "/usb"):
		return "USB"
	case strings.Contains(dir, "/ata"):
		return "SATA"
	case strings.Contains(dir, "/virtio"), strings.Contains(dir, "/MSFT1000"), strings.Contains(dir, "/VMBUS"):
		// MSFT1000 and VMBUS are Hyper-V's VMBus: WSL 2 and Hyper-V
		// guests see their virtual disks as SCSI disks below it.
		return "Virtual"
	}
	return ""
}

func readSys(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a sysfs attribute below the device's directory
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
