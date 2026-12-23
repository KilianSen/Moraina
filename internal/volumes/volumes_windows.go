package volumes

import (
	"golang.org/x/sys/windows"
)

// List returns the mounted drives that have a filesystem.
func List() []Volume {
	var out []Volume
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		switch windows.GetDriveType(p) {
		case windows.DRIVE_NO_ROOT_DIR, windows.DRIVE_UNKNOWN:
			continue
		}
		var free, total, totalFree uint64
		if windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree) != nil {
			continue // e.g. an empty card reader or optical drive
		}
		label := make([]uint16, windows.MAX_PATH+1)
		fsName := make([]uint16, windows.MAX_PATH+1)
		_ = windows.GetVolumeInformation(p, &label[0], uint32(len(label)), nil, nil, nil, &fsName[0], uint32(len(fsName)))
		out = append(out, Volume{
			Path:  root,
			Label: windows.UTF16ToString(label),
			FS:    windows.UTF16ToString(fsName),
			Total: int64(total),
			Free:  int64(totalFree),
		})
	}
	return out
}
