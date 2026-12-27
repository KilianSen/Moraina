package health

import (
	"encoding/binary"
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ioctlSCSIPassThrough is IOCTL_SCSI_PASS_THROUGH (ntddscsi.h): the
// buffered variant, so the data and sense buffers lie inside the one
// buffer handed to the driver and no user pointer goes down the stack.
// It needs a handle opened for reading and writing (administrator).
const ioctlSCSIPassThrough = 0x0004D004

// SCSI_PASS_THROUGH: Length (USHORT), ScsiStatus, PathId, TargetId, Lun,
// CdbLength, SenseInfoLength, DataIn (UCHAR), DataTransferLength,
// TimeOutValue (ULONG), DataBufferOffset (ULONG_PTR), SenseInfoOffset
// (ULONG), Cdb[16]. The struct is aligned to a pointer.
var (
	sptDataOffsetAt = (20 + ptrSize - 1) / ptrSize * ptrSize // DataBufferOffset
	sptSenseAt      = sptDataOffsetAt + ptrSize              // SenseInfoOffset
	sptCDBAt        = sptSenseAt + 4                         // Cdb
	sptSize         = (sptCDBAt + 16 + ptrSize - 1) / ptrSize * ptrSize
)

const (
	sptSenseLen      = 32
	sptTimeout       = 10 // seconds
	scsiIoctlDataIn  = 1
	scsiIoctlNoData  = 2 // SCSI_IOCTL_DATA_UNSPECIFIED
	sptStatusAt      = 2
	sptCDBLengthAt   = 6
	sptSenseLenAt    = 7
	sptDataInAt      = 8
	sptTransferLenAt = 12
	sptTimeoutAt     = 16
)

// buildSPT lays out SCSI_PASS_THROUGH followed by the sense buffer and the
// data buffer.
func buildSPT(cdb []byte, dataLen int) ([]byte, error) {
	if len(cdb) == 0 || len(cdb) > 16 || dataLen < 0 || dataLen > 64*1024 {
		return nil, errors.New("bad pass-through request")
	}
	buf := make([]byte, sptSize+sptSenseLen+dataLen)
	binary.LittleEndian.PutUint16(buf[0:], uint16(sptSize))
	buf[sptCDBLengthAt] = byte(len(cdb))
	buf[sptSenseLenAt] = sptSenseLen
	if dataLen > 0 {
		buf[sptDataInAt] = scsiIoctlDataIn
	} else {
		buf[sptDataInAt] = scsiIoctlNoData
	}
	binary.LittleEndian.PutUint32(buf[sptTransferLenAt:], uint32(dataLen))
	binary.LittleEndian.PutUint32(buf[sptTimeoutAt:], sptTimeout)
	dataOff := uint64(sptSize + sptSenseLen)
	if ptrSize == 8 {
		binary.LittleEndian.PutUint64(buf[sptDataOffsetAt:], dataOff)
	} else {
		binary.LittleEndian.PutUint32(buf[sptDataOffsetAt:], uint32(dataOff))
	}
	binary.LittleEndian.PutUint32(buf[sptSenseAt:], uint32(sptSize))
	copy(buf[sptCDBAt:], cdb)
	return buf, nil
}

// parseSPT reads the outcome from the buffer the driver handed back: the
// SCSI status, the sense data (as long as SenseInfoLength now says, within
// the buffer) and the data, copied into data.
func parseSPT(buf, data []byte) (byte, []byte) {
	status := buf[sptStatusAt]
	senseLen := min(int(buf[sptSenseLenAt]), sptSenseLen)
	sense := append([]byte(nil), buf[sptSize:sptSize+senseLen]...)
	if len(data) > 0 {
		n := min(int(binary.LittleEndian.Uint32(buf[sptTransferLenAt:])), len(data), len(buf)-sptSize-sptSenseLen)
		copy(data, buf[sptSize+sptSenseLen:sptSize+sptSenseLen+n])
	}
	return status, sense
}

// scsiTransport sends SCSI commands to the device through h.
func scsiTransport(h windows.Handle) satTransport {
	return func(cdb, data []byte) (byte, []byte, error) {
		buf, err := buildSPT(cdb, len(data))
		if err != nil {
			return 0, nil, err
		}
		var n uint32
		if err := windows.DeviceIoControl(h, ioctlSCSIPassThrough, &buf[0], uint32(len(buf)), &buf[0], uint32(len(buf)), &n, nil); err != nil {
			if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) || errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
				return 0, nil, errSATUnsupported
			}
			return 0, nil, err
		}
		if int(n) < sptSize {
			return 0, nil, errors.New("short pass-through reply")
		}
		status, sense := parseSPT(buf, data)
		return status, sense, nil
	}
}

// IOCTL_STORAGE_GET_DEVICE_NUMBER and the disk interface class.
const ioctlStorageGetDeviceNumber = 0x002D1080

var guidDevInterfaceDisk = windows.GUID{Data1: 0x53F56307, Data2: 0xB6BF, Data3: 0x11D0, Data4: [8]byte{0x94, 0xF2, 0x00, 0xA0, 0xC9, 0x1E, 0xFB, 0x8B}}

var (
	cfgmgr32            = windows.NewLazySystemDLL("cfgmgr32.dll")
	procCMLocateDevNode = cfgmgr32.NewProc("CM_Locate_DevNodeW")
	procCMGetParent     = cfgmgr32.NewProc("CM_Get_Parent")
	procCMGetDeviceID   = cfgmgr32.NewProc("CM_Get_Device_IDW")

	errNoDiskInterface = errors.New("no disk interface with this number")
	errNoUSBParent     = errors.New("no USB device above the disk")
)

const (
	maxDeviceIDLen = 200 // MAX_DEVICE_ID_LEN
	cmSuccess      = 0   // CR_SUCCESS
	// bridgeMaxParentLevels bounds the walk up from the disk's node.
	bridgeMaxParentLevels = 4
	physicalDrivePrefix   = `\\.\physicaldrive`
)

// usbBridgeOf finds the USB device a disk (\\.\PhysicalDriveN) hangs off,
// from the Plug and Play tree: the disk's device node (USBSTOR\… for
// bulk-only bridges, SCSI\… below UASPStor for UAS ones) and its parents
// up to the USB\VID_xxxx&PID_xxxx node. Only Plug and Play queries and the
// disk class driver's device number are used: nothing reaches the drive.
func usbBridgeOf(path string) (Bridge, error) {
	n, ok := diskNumber(path)
	if !ok {
		return Bridge{}, errNoDiskInterface
	}
	list, err := windows.CM_Get_Device_Interface_List("", &guidDevInterfaceDisk, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
	if err != nil {
		return Bridge{}, err
	}
	for _, iface := range list {
		if num, err := interfaceDiskNumber(iface); err != nil || num != n {
			continue
		}
		id, ok := instanceIDOfInterface(iface)
		if !ok {
			return Bridge{}, errNoDiskInterface
		}
		return bridgeAbove(id)
	}
	return Bridge{}, errNoDiskInterface
}

// diskNumber reads N from \\.\PhysicalDriveN.
func diskNumber(path string) (uint32, bool) {
	p := strings.ToLower(path)
	if !strings.HasPrefix(p, physicalDrivePrefix) {
		return 0, false
	}
	var n uint32
	digits := p[len(physicalDrivePrefix):]
	if digits == "" || len(digits) > 4 {
		return 0, false
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + uint32(c-'0')
	}
	return n, true
}

// interfaceDiskNumber asks the disk class driver for the disk number of a
// disk interface, through a handle opened with no access.
func interfaceDiskNumber(iface string) (uint32, error) {
	h, err := openDevice(iface, noAccess)
	if err != nil {
		return 0, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	// STORAGE_DEVICE_NUMBER: DeviceType, DeviceNumber, PartitionNumber.
	b, err := ioctl(h, ioctlStorageGetDeviceNumber, nil, 12)
	if err != nil {
		return 0, err
	}
	if len(b) < 8 {
		return 0, errors.New("short device number")
	}
	return binary.LittleEndian.Uint32(b[4:]), nil
}

// instanceIDOfInterface turns a device interface path into its device's
// instance ID: \\?\usbstor#disk&ven_x&prod_y#0123&0#{guid} is
// USBSTOR\DISK&VEN_X&PROD_Y\0123&0.
func instanceIDOfInterface(iface string) (string, bool) {
	s := iface
	for _, p := range []string{`\\?\`, `\\.\`, `\??\`} {
		s = strings.TrimPrefix(s, p)
	}
	i := strings.LastIndex(s, "#{")
	if i < 0 {
		return "", false
	}
	parts := strings.Split(s[:i], "#")
	if len(parts) < 3 {
		return "", false
	}
	return strings.ToUpper(strings.Join(parts, `\`)), true
}

// bridgeAbove walks up the device tree from the device with this instance
// ID to the first USB\VID_&PID_ node.
func bridgeAbove(instanceID string) (Bridge, error) {
	p, err := windows.UTF16PtrFromString(instanceID)
	if err != nil {
		return Bridge{}, err
	}
	var node uint32
	if r, _, _ := procCMLocateDevNode.Call(uintptr(unsafe.Pointer(&node)), uintptr(unsafe.Pointer(p)), 0); r != cmSuccess {
		return Bridge{}, errNoUSBParent
	}
	for range bridgeMaxParentLevels {
		var parent uint32
		if r, _, _ := procCMGetParent.Call(uintptr(unsafe.Pointer(&parent)), uintptr(node), 0); r != cmSuccess {
			break
		}
		buf := make([]uint16, maxDeviceIDLen+1)
		if r, _, _ := procCMGetDeviceID.Call(uintptr(parent), uintptr(unsafe.Pointer(&buf[0])), uintptr(maxDeviceIDLen), 0); r != cmSuccess {
			break
		}
		if b, ok := bridgeFromInstanceID(windows.UTF16ToString(buf)); ok {
			return b, nil
		}
		node = parent
	}
	return Bridge{}, errNoUSBParent
}
