package volumes

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows"
)

// candidates returns the drive letters that have a filesystem. Only the
// drive type and DOS device mapping are asked here: they are answered
// locally, while the size and label of a network drive need the server.
func candidates() []Volume {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []Volume
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		drive := string(rune('A' + i))
		root := drive + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		v := Volume{Path: root}
		switch windows.GetDriveType(p) {
		case windows.DRIVE_NO_ROOT_DIR, windows.DRIVE_UNKNOWN:
			continue
		case windows.DRIVE_REMOTE:
			v.Network = true
			v.Label = "Network Drive"
		case windows.DRIVE_REMOVABLE:
			v.Label = "Removable Disk"
		case windows.DRIVE_CDROM:
			v.Label = "CD Drive"
		case windows.DRIVE_RAMDISK:
			v.Label = "RAM Disk"
		default:
			v.Label = "Local Disk"
		}
		// A subst drive is a folder of another drive under a new letter:
		// say which, as its size and free space are that drive's.
		if target := substTarget(drive + ":"); target != "" {
			v.Label = "Subst of " + target
		}
		out = append(out, v)
	}
	return out
}

// substTarget returns the folder a drive created with subst stands for,
// or "" for other drives. Their DOS device maps to \??\C:\folder, while
// real volumes map to \Device\… and network drives to a redirector.
func substTarget(drive string) string {
	p, err := windows.UTF16PtrFromString(drive)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 1024)
	n, err := windows.QueryDosDevice(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		return ""
	}
	target := windows.UTF16ToString(buf[:n])
	if rest, ok := strings.CutPrefix(target, `\??\`); ok && !strings.HasPrefix(rest, "UNC") {
		return rest
	}
	return ""
}

// statVolume asks for the size, label and filesystem of a drive. Total and
// Free are what the current user can use, so that with disk quotas both
// shrink to the quota, like on Linux and macOS where Free leaves out the
// blocks reserved for root.
func statVolume(v Volume) (Volume, error) {
	p, err := windows.UTF16PtrFromString(v.Path)
	if err != nil {
		return v, err
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree); err != nil {
		if errors.Is(err, windows.ERROR_NOT_READY) && !v.Network {
			return v, errSkip // an empty card reader or optical drive
		}
		return v, err
	}
	label := make([]uint16, windows.MAX_PATH+1)
	fsName := make([]uint16, windows.MAX_PATH+1)
	_ = windows.GetVolumeInformation(p, &label[0], uint32(len(label)), nil, nil, nil, &fsName[0], uint32(len(fsName)))
	if l := windows.UTF16ToString(label); l != "" && !strings.HasPrefix(v.Label, "Subst of ") {
		v.Label = l
	}
	v.FS = windows.UTF16ToString(fsName)
	v.Total = int64(total)
	v.Free = int64(free)
	return v, nil
}
