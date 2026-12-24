package drive

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetDiskFreeSpace = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetDiskFreeSpaceW")

// volumeCompression asks the volume path is on for its filesystem, its
// flags and its cluster size.
func volumeCompression(path string) (fs string, flags uint32, cluster int64, known bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", 0, 0, false
	}
	root := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &root[0], uint32(len(root))); err != nil {
		return "", 0, 0, false
	}
	fsName := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, &flags, &fsName[0], uint32(len(fsName))); err != nil {
		return "", 0, 0, false
	}
	var spc, bps, free, total uint32
	r, _, _ := procGetDiskFreeSpace.Call(uintptr(unsafe.Pointer(&root[0])),
		uintptr(unsafe.Pointer(&spc)), uintptr(unsafe.Pointer(&bps)),
		uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&total)))
	if r == 0 {
		return "", 0, 0, false
	}
	return windows.UTF16ToString(fsName), flags, int64(spc) * int64(bps), true
}
