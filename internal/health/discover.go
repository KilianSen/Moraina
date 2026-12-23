package health

import (
	"runtime"
	"slices"
	"strings"

	"diskvis/internal/drive"
)

// Disk is a physical device and the volumes on it.
type Disk struct {
	Device
	// Volumes are the drives or mount points that lie on it.
	Volumes []string
}

// Discover finds the physical devices the given volumes (drive letters or
// mount points) lie on, through package drive: each device once, with the
// volumes on it, in the order first seen. Volumes whose device is unknown
// are left out.
func Discover(paths []string) []Disk {
	return discover(paths, drive.Of)
}

func discover(paths []string, of func(string) (drive.Info, error)) []Disk {
	var out []Disk
	index := map[string]int{}
	for _, p := range paths {
		info, err := of(p)
		if err != nil || info.Device == "" || skipDevice(info.Device) {
			continue
		}
		key := info.Device
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			key = strings.ToLower(key)
		}
		if i, ok := index[key]; ok {
			if !slices.Contains(out[i].Volumes, p) {
				out[i].Volumes = append(out[i].Volumes, p)
			}
			continue
		}
		index[key] = len(out)
		out = append(out, Disk{Device{Path: info.Device, Info: info}, []string{p}})
	}
	return out
}

// skipDevice leaves out devices that are no drive: loop devices (snaps,
// mounted images) and RAM disks.
func skipDevice(dev string) bool {
	for _, p := range []string{"/dev/loop", "/dev/ram", "/dev/zram"} {
		if strings.HasPrefix(dev, p) {
			return true
		}
	}
	return false
}
