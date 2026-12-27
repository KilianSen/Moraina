package health

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Self-tests on Linux, as root:
//
//   - NVMe: Device Self-test and the Device Self-test log through
//     NVME_IOCTL_ADMIN_CMD on the controller (/dev/nvme0).
//   - ATA (SATA, and USB bridges that translate SAT): SMART commands in
//     ATA PASS-THROUGH (16) through SG_IO on the disk (/dev/sda).
//
// A disk the kernel has runtime-suspended is not touched (any command
// would resume it), and an ATA disk is asked CHECK POWER MODE, which the
// standard has it answer without spinning up, before anything else.

// sgIOHdr is struct sg_io_hdr (scsi/sg.h); Go lays it out as C does.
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
	// SCSI status CHECK CONDITION: with CK_COND, how the registers come
	// back.
	scsiCheckCondition = 0x02
)

// The ATA commands sent through SG_IO (as read_windows.go sends them
// through ATA pass-through): SMART, and CHECK POWER MODE with a seed in
// the count register that is no valid answer, so that a bridge handing
// the input back is not read as "standby".
const (
	sgCmdSMART          = 0xB0
	sgCmdCheckPowerMode = 0xE5
	sgPowerModeSeed     = 0x5A
)

// sgStandby reads CHECK POWER MODE's answer: 00h, 01h standby, 40h, 41h
// NV cache states of a spun-down disk.
func sgStandby(count byte) bool {
	return count == 0x00 || count == 0x01 || count == 0x40 || count == 0x41
}

var sdName = regexp.MustCompile(`^sd[a-z]+$`)

func nativeSelfTestOps() selfTestOps {
	return selfTestOps{status: selfTestStatusLinux, canStart: canStartLinux, start: selfTestStartLinux}
}

func canStartLinux(dev Device, p Protocol) bool {
	name := filepath.Base(dev.Path)
	return (p == ProtocolNVMe && nvmeName.MatchString(name)) || (p == ProtocolATA && sdName.MatchString(name))
}

// linuxDevice checks that dev is a whole disk below /dev this code knows
// how to talk to, and returns its name.
func linuxDevice(dev Device) (string, bool) {
	if !strings.HasPrefix(dev.Path, "/dev/") || strings.Contains(dev.Path[5:], "/") {
		return "", false
	}
	name := dev.Path[5:]
	return name, nvmeName.MatchString(name) || sdName.MatchString(name)
}

func runtimeSuspended(name string) bool {
	return readSys(filepath.Join(sysBlock, name), "device/power/runtime_status") == "suspended"
}

func permissionErr(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES)
}

func selfTestStatusLinux(dev Device) (SelfTestStatus, error) {
	st := SelfTestStatus{Device: dev.Path, Protocol: ProtocolUnknown, Progress: -1, Log: []SelfTestEntry{}}
	name, ok := linuxDevice(dev)
	if !ok {
		return st, errSelfTestUnsupported
	}
	if m := nvmeName.FindStringSubmatch(name); m != nil {
		st.Protocol = ProtocolNVMe
		if runtimeSuspended(name) {
			st.Asleep = true
			st.note(ErrAsleep.Error())
			return st, nil
		}
		return nvmeSelfTestLinux(st, m[1])
	}
	st.Protocol = ProtocolATA
	if runtimeSuspended(name) {
		st.Asleep = true
		st.note(ErrAsleep.Error())
		return st, nil
	}
	return ataSelfTestLinux(st, dev.Path)
}

func nvmeSelfTestLinux(st SelfTestStatus, ctrl string) (SelfTestStatus, error) {
	f, err := os.Open(filepath.Join(devDir, ctrl)) //nolint:gosec // G304: an NVMe controller below /dev, its name checked
	if err != nil {
		if permissionErr(err) {
			st.NeedsAdmin = true
			return st, nil
		}
		return st, err
	}
	defer func() { _ = f.Close() }()
	fd := f.Fd()
	logb := make([]byte, nvmeSelfTestLogSize)
	if err := nvmeAdmin(fd, nvmeAdminGetLogPage, nvmeNSIDAll, nvmeSelfTestLogCDW10, logb); err != nil {
		if permissionErr(err) {
			st.NeedsAdmin = true
			return st, nil
		}
		return st, errSelfTestUnsupported
	}
	l, err := parseNVMeSelfTestLog(logb)
	if err != nil {
		return st, err
	}
	st.Known, st.Supported = true, true
	st.Running, st.RunningKind, st.Progress, st.Log = l.running, l.kind, l.progress, l.entries
	st.ShortMinutes = nvmeShortMinutes
	id := make([]byte, nvmeIdentifySize)
	if nvmeAdmin(fd, nvmeAdminIdentify, 0, nvmeIdentifyCNSCtl, id) == nil {
		if ok, ext, err := nvmeSelfTestCaps(id); err == nil {
			st.Supported, st.ExtendedMinutes = ok, ext
		}
	}
	smart := make([]byte, nvmeSMARTLogSize)
	if nvmeAdmin(fd, nvmeAdminGetLogPage, nvmeNSIDAll, uint32(nvmeSMARTLogSize/4-1)<<16|nvmeLogSMART, smart) == nil {
		if l, err := ParseNVMeSMARTLog(smart); err == nil {
			st.PowerOnHours = new(int64(min(l.PowerOnHours, 1<<62)))
		}
	}
	return st, nil
}

func ataSelfTestLinux(st SelfTestStatus, path string) (SelfTestStatus, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0) //nolint:gosec // G304: a disk below /dev, its name checked
	if err != nil {
		if permissionErr(err) {
			st.NeedsAdmin = true
			return st, nil
		}
		return st, err
	}
	defer func() { _ = f.Close() }()
	fd := f.Fd()
	sense := make([]byte, 32)
	if err := sgATA(fd, satCDB(sgCmdCheckPowerMode, [5]byte{0, sgPowerModeSeed}, false, true), nil, sense); err == nil {
		if count, _, ok := satRegisters(sense); ok && count != sgPowerModeSeed && sgStandby(count) {
			st.Asleep = true
			st.note(ErrAsleep.Error())
			return st, nil
		}
	} else if permissionErr(err) {
		st.NeedsAdmin = true
		return st, nil
	}
	data := make([]byte, ataSectorSize)
	if err := sgATA(fd, satCDB(sgCmdSMART, [5]byte{ataSMARTReadData, 1, 1, ataSMARTSignatureMid, ataSMARTSignatureHi}, true, false), data, nil); err != nil {
		if permissionErr(err) {
			st.NeedsAdmin = true
			return st, nil
		}
		return st, errSelfTestUnsupported
	}
	if err := applyATASelfTestData(&st, data); err != nil {
		return st, err
	}
	logb := make([]byte, ataSectorSize)
	if err := sgATA(fd, satCDB(sgCmdSMART, ataReadLogRegisters(ataLogSelfTest), true, false), logb, nil); err == nil {
		applyATASelfTestLog(&st, logb)
	} else {
		st.note("The self-test log could not be read: " + err.Error())
	}
	return st, nil
}

func selfTestStartLinux(dev Device, kind SelfTestKind) error {
	name, ok := linuxDevice(dev)
	if !ok {
		return errSelfTestUnsupported
	}
	if m := nvmeName.FindStringSubmatch(name); m != nil {
		cdw10, err := nvmeSelfTestCDW10(kind)
		if err != nil {
			return err
		}
		f, err := os.Open(filepath.Join(devDir, m[1]))
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		return nvmeAdminNoData(f.Fd(), nvmeAdminDeviceSelfTest, nvmeNSIDAll, cdw10)
	}
	regs, err := ataSelfTestRegisters(kind)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(dev.Path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	err = sgATA(f.Fd(), satCDB(sgCmdSMART, regs, false, false), nil, nil)
	return err
}

// nvmeAdminNoData sends an admin command that transfers no data.
func nvmeAdminNoData(fd uintptr, opcode uint8, nsid, cdw10 uint32) error {
	cmd := nvmeAdminCmd{Opcode: opcode, NSID: nsid, CDW10: cdw10, TimeoutMs: 5000}
	r, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, nvmeIoctlAdminCmd, uintptr(unsafe.Pointer(&cmd))) //nolint:gosec // G103: cmd is struct nvme_passthru_cmd
	if errno != 0 {
		return errno
	}
	if r != 0 {
		return errors.New("NVMe status 0x" + strconv.FormatUint(uint64(r), 16))
	}
	return nil
}

// sgATA sends an ATA PASS-THROUGH CDB through SG_IO, reading len(data)
// bytes into data (none if empty) and the sense data into sense. With
// CK_COND, CHECK CONDITION is how the registers come back: then the
// command failed only if the returned status has ERR set.
func sgATA(fd uintptr, cdb [16]byte, data, sense []byte) error {
	if sense == nil {
		sense = make([]byte, 32)
	}
	c := make([]byte, len(cdb)) // on the heap, where the kernel reads it
	copy(c, cdb[:])
	hdr := sgIOHdr{
		InterfaceID:    'S',
		DxferDirection: sgDxferNone,
		CmdLen:         uint8(len(cdb)),
		MxSbLen:        uint8(len(sense)),
		Cmdp:           uintptr(unsafe.Pointer(&c[0])),     //nolint:gosec // G103: SG_IO reads the CDB, kept alive below
		Sbp:            uintptr(unsafe.Pointer(&sense[0])), //nolint:gosec // G103: SG_IO writes the sense data, kept alive below
		Timeout:        sgTimeoutMs,
	}
	if len(data) > 0 {
		hdr.DxferDirection = sgDxferFromDv
		hdr.DxferLen = uint32(len(data))
		hdr.Dxferp = uintptr(unsafe.Pointer(&data[0])) //nolint:gosec // G103: SG_IO writes DxferLen bytes to data, kept alive below
	}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, sgIO, uintptr(unsafe.Pointer(&hdr))) //nolint:gosec // G103: hdr is struct sg_io_hdr
	runtime.KeepAlive(c)
	runtime.KeepAlive(data)
	runtime.KeepAlive(sense)
	if errno != 0 {
		return errno
	}
	if hdr.HostStatus != 0 {
		return errors.New("SG_IO host status 0x" + strconv.FormatUint(uint64(hdr.HostStatus), 16))
	}
	switch hdr.Status {
	case 0:
		return nil
	case scsiCheckCondition:
		if cdb[2]&satCkCond != 0 {
			if _, status, ok := satRegisters(sense[:min(int(hdr.SbLenWr), len(sense))]); ok && status&0x01 == 0 {
				return nil
			}
		}
		return errors.New("the drive rejected the command")
	}
	return errors.New("SCSI status 0x" + strconv.FormatUint(uint64(hdr.Status), 16))
}
