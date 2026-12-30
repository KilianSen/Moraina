package health

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// sgIOHdr is struct sg_io_hdr (scsi/sg.h), laid out as C lays it out on
// every architecture Go and Linux share.
type sgIOHdr struct {
	InterfaceID    int32
	DxferDirection int32
	CmdLen         uint8
	MxSbLen        uint8
	IovecCount     uint16
	DxferLen       uint32
	Dxferp         uintptr
	Cmdp           uintptr
	Sbp            uintptr
	Timeout        uint32
	Flags          uint32
	PackID         int32
	UsrPtr         uintptr
	Status         uint8
	MaskedStatus   uint8
	MsgStatus      uint8
	SbLenWr        uint8
	HostStatus     uint16
	DriverStatus   uint16
	Resid          int32
	Duration       uint32
	Info           uint32
}

const (
	sgIO          = 0x2285
	sgDxferNone   = -1
	sgDxferFromDv = -3
	sgTimeoutMs   = 10000
	sgSenseLen    = 32
)

// sgTransport sends SCSI commands to the device open as fd through SG_IO.
// The kernel lets only a process with CAP_SYS_RAWIO (root) send ATA
// PASS-THROUGH; others get EPERM.
func sgTransport(fd uintptr) satTransport {
	return func(cdb, data []byte) (byte, []byte, error) {
		if len(cdb) == 0 || len(cdb) > 16 {
			return 0, nil, errors.New("bad pass-through request")
		}
		cmd := append([]byte(nil), cdb...)
		sense := make([]byte, sgSenseLen)
		hdr := sgIOHdr{
			InterfaceID:    'S',
			DxferDirection: sgDxferNone,
			CmdLen:         uint8(len(cmd)),
			MxSbLen:        sgSenseLen,
			Cmdp:           uintptr(unsafe.Pointer(&cmd[0])),   //nolint:gosec // G103: the kernel reads CmdLen bytes, kept alive below
			Sbp:            uintptr(unsafe.Pointer(&sense[0])), //nolint:gosec // G103: the kernel writes at most MxSbLen bytes
			Timeout:        sgTimeoutMs,
		}
		if len(data) > 0 {
			hdr.DxferDirection = sgDxferFromDv
			hdr.DxferLen = uint32(len(data))
			hdr.Dxferp = uintptr(unsafe.Pointer(&data[0])) //nolint:gosec // G103: the kernel writes at most DxferLen bytes
		}
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, sgIO, uintptr(unsafe.Pointer(&hdr))) //nolint:gosec // G103: hdr is struct sg_io_hdr
		runtime.KeepAlive(cmd)
		runtime.KeepAlive(sense)
		runtime.KeepAlive(data)
		if errno != 0 {
			if errno == unix.EINVAL || errno == unix.ENOTTY {
				return 0, nil, errSATUnsupported
			}
			return 0, nil, errno
		}
		if hdr.HostStatus != 0 {
			return 0, nil, errors.New("the host adapter failed the command")
		}
		n := min(int(hdr.SbLenWr), len(sense))
		return hdr.Status, sense[:n], nil
	}
}

// sdName is a SCSI disk: SATA through libata, USB, SAS.
var sdName = regexp.MustCompile(`^sd[a-z]+$`)

// readSATLinux reads a SCSI disk (SATA through libata, a USB bridge)
// through ATA PASS-THROUGH. It needs root; for others it changes nothing
// and returns false. A disk whose power mode cannot be read is asked
// further only if awake (it does not rotate, or its I/O counters show it
// in use); otherwise it is not (false, h.powerUnknown set), and Read
// leaves it unread, smartctl included.
func readSATLinux(h *Health, name string, awake func() bool) bool {
	f, err := os.OpenFile(filepath.Join(devDir, name), os.O_RDONLY|unix.O_NONBLOCK, 0) //nolint:gosec // G304: a disk below /dev named by sysfs
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	send := sgTransport(f.Fd())
	asleep, err := satRead(h, send, false)
	if errors.Is(err, errPowerUnknown) && awake() {
		asleep, err = satRead(h, send, true)
	}
	switch {
	case asleep:
		h.Asleep = true
		h.method("power-state(sat-check-power-mode)")
		h.note(ErrAsleep.Error())
		return true
	case errors.Is(err, unix.EPERM), errors.Is(err, unix.EACCES):
		return false
	case errors.Is(err, errPowerUnknown):
		// Read explains.
		h.powerUnknown = true
		h.method("power-state(unknown)")
		return false
	case err != nil:
		if h.bridge.IsUSB() {
			h.behind = behindBridge
		}
		return false
	}
	return true
}

// usbBridgeLinux finds the USB device above a disk in sysfs: the
// device's directory resolved, then up its parents to the one with
// idVendor and idProduct (…/usb2/2-1, above the interface 2-1:1.0, the
// SCSI host and the target).
func usbBridgeLinux(dir string) Bridge {
	dev, err := filepath.EvalSymlinks(filepath.Join(dir, "device"))
	if err != nil {
		return Bridge{}
	}
	d := dev
	for range 10 {
		if v := readSys(d, "idVendor"); v != "" {
			if b, ok := bridgeFromSysfs(v, readSys(d, "idProduct")); ok {
				return b
			}
			return Bridge{Kind: BridgeUnknown}
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return Bridge{}
}
