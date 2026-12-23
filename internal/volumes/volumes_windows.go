package volumes

import (
	"errors"

	"golang.org/x/sys/windows"
)

// candidates returns the drive letters that have a filesystem. Only the
// drive type is asked here: it is answered locally, while the size and label
// of a network drive need the server.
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
		root := string(rune('A'+i)) + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		switch windows.GetDriveType(p) {
		case windows.DRIVE_NO_ROOT_DIR, windows.DRIVE_UNKNOWN:
			continue
		case windows.DRIVE_REMOTE:
			out = append(out, Volume{Path: root, Network: true})
		default:
			out = append(out, Volume{Path: root})
		}
	}
	return out
}

// statVolume asks for the size, label and filesystem of a drive.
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
	v.Label = windows.UTF16ToString(label)
	v.FS = windows.UTF16ToString(fsName)
	v.Total = int64(total)
	v.Free = int64(totalFree)
	return v, nil
}
