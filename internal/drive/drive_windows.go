package drive

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// IOCTL_STORAGE_QUERY_PROPERTY and the property IDs it is asked for.
const (
	ioctlStorageQueryProperty   = 0x002D1400
	ioctlVolumeGetDiskExtents   = 0x00560000
	storageDeviceProperty       = 0
	storageDeviceSeekPenalty    = 7
	storageDeviceTrim           = 8
	propertyStandardQuery       = 0
	storageDescriptorBufferSize = 1024
)

// busTypes maps STORAGE_BUS_TYPE to a name.
var busTypes = map[uint32]string{
	1: "SCSI", 2: "ATAPI", 3: "ATA", 4: "IEEE 1394", 5: "SSA", 6: "Fibre Channel",
	7: "USB", 8: "RAID", 9: "iSCSI", 10: "SAS", 11: "SATA", 12: "SD", 13: "MMC",
	14: "Virtual", 15: "Virtual", 16: "Storage Spaces", 17: "NVMe", 18: "SCM", 19: "UFS",
}

func query(path string) (Info, error) {
	info := Info{Kind: KindUnknown}
	h, device, err := openDevice(path)
	if err != nil {
		return info, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	info.Device = device

	if b, err := storageQuery(h, storageDeviceProperty); err == nil {
		parseDeviceDescriptor(b, &info)
	}
	if b, err := storageQuery(h, storageDeviceSeekPenalty); err == nil && len(b) >= 9 {
		if b[8] != 0 {
			info.Kind = KindHDD
		} else {
			info.Kind = KindSSD
		}
	}
	if b, err := storageQuery(h, storageDeviceTrim); err == nil && len(b) >= 9 {
		info.TrimSupported = new(b[8] != 0)
	}
	if fs := filesystemOf(path); fs != "" {
		info.TrimEnabled = trimEnabled(fs)
	}
	return info, nil
}

// openDevice opens the disk the path's volume is on, with no access rights:
// enough for the property queries, and allowed without elevation. A volume
// on one disk is asked through that disk (\\.\PhysicalDriveN); a volume the
// disk extents query fails for (spanned, Storage Spaces, virtual) is asked
// itself, which the storage stack answers for most of them.
func openDevice(path string) (windows.Handle, string, error) {
	vol, err := volumeDevice(path)
	if err != nil {
		return 0, "", err
	}
	vh, err := openNoAccess(vol)
	if err != nil {
		return 0, "", fmt.Errorf("open %s: %w", vol, err)
	}
	if n, ok := singleDisk(vh); ok {
		disk := fmt.Sprintf(`\\.\PhysicalDrive%d`, n)
		if dh, err := openNoAccess(disk); err == nil {
			_ = windows.CloseHandle(vh)
			return dh, disk, nil
		}
	}
	return vh, vol, nil
}

// volumeDevice returns \\?\Volume{guid} for the volume path is on.
func volumeDevice(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	root := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &root[0], uint32(len(root))); err != nil {
		return "", fmt.Errorf("volume of %s: %w", path, err)
	}
	guid := make([]uint16, 64)
	if err := windows.GetVolumeNameForVolumeMountPoint(&root[0], &guid[0], uint32(len(guid))); err != nil {
		return "", fmt.Errorf("volume of %s: %w", path, err)
	}
	return strings.TrimSuffix(windows.UTF16ToString(guid), `\`), nil
}

func openNoAccess(name string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, 0, 0)
}

// singleDisk returns the disk number of a volume that lies on one disk.
func singleDisk(h windows.Handle) (uint32, bool) {
	// VOLUME_DISK_EXTENTS: a count, padding, then DISK_EXTENT entries of
	// 24 bytes (disk number, padding, offset, length).
	var buf [8 + 24*4]byte
	var n uint32
	if err := windows.DeviceIoControl(h, ioctlVolumeGetDiskExtents, nil, 0, &buf[0], uint32(len(buf)), &n, nil); err != nil {
		return 0, false
	}
	if n < 8+24 || binary.LittleEndian.Uint32(buf[0:]) != 1 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(buf[8:]), true
}

func storageQuery(h windows.Handle, property uint32) ([]byte, error) {
	// STORAGE_PROPERTY_QUERY: PropertyId, QueryType, AdditionalParameters.
	var in [12]byte
	binary.LittleEndian.PutUint32(in[0:], property)
	binary.LittleEndian.PutUint32(in[4:], propertyStandardQuery)
	out := make([]byte, storageDescriptorBufferSize)
	var n uint32
	err := windows.DeviceIoControl(h, ioctlStorageQueryProperty, &in[0], uint32(len(in)),
		&out[0], uint32(len(out)), &n, nil)
	if err != nil {
		return nil, err
	}
	if n < 8 {
		return nil, errors.New("short storage descriptor")
	}
	return out[:n], nil
}

// parseDeviceDescriptor reads a STORAGE_DEVICE_DESCRIPTOR (version, size,
// device type, modifier, removable, queueing, then the offsets of vendor,
// product, revision and serial number, then the bus type): the removable
// flag, the bus type and the vendor and product strings, which are given
// as offsets into the buffer.
func parseDeviceDescriptor(b []byte, info *Info) {
	if len(b) < 32 {
		return
	}
	info.Removable = b[10] != 0
	info.Bus = busTypes[binary.LittleEndian.Uint32(b[28:])]
	vendor := cString(b, binary.LittleEndian.Uint32(b[12:]))
	product := cString(b, binary.LittleEndian.Uint32(b[16:]))
	info.Model = strings.TrimSpace(strings.Join(strings.Fields(vendor+" "+product), " "))
}

// cString returns the NUL-terminated string at off, "" for offset 0.
func cString(b []byte, off uint32) string {
	if off == 0 || int(off) >= len(b) {
		return ""
	}
	s := b[off:]
	if i := bytes.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(string(s))
}

func filesystemOf(path string) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	root := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &root[0], uint32(len(root))); err != nil {
		return ""
	}
	fsName := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, nil, &fsName[0], uint32(len(fsName))); err != nil {
		return ""
	}
	return windows.UTF16ToString(fsName)
}

// trimEnabled reads whether Windows sends TRIM for the filesystem, the
// value fsutil behavior query DisableDeleteNotify shows (0: TRIM on). The
// key is readable without elevation. nil when the value is not there.
func trimEnabled(fs string) *bool {
	name := "DisableDeleteNotification"
	if strings.EqualFold(fs, "ReFS") {
		name = "RefsDisableDeleteNotification"
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\FileSystem`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer func() { _ = k.Close() }()
	v, _, err := k.GetIntegerValue(name)
	if err != nil {
		return nil
	}
	return new(v == 0)
}
