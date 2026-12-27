package health

import (
	"errors"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// Self-tests on Windows:
//
//   - ATA (SATA): SMART EXECUTE OFF-LINE IMMEDIATE, SMART READ DATA and
//     SMART READ LOG through IOCTL_ATA_PASS_THROUGH, which needs a handle
//     opened for reading and writing (administrator).
//   - NVMe: the Device Self-test log and Identify Controller are read
//     through IOCTL_STORAGE_QUERY_PROPERTY (StorageDeviceProtocolSpecific-
//     Property), as the health log is. Starting a test is not done
//     natively: Microsoft documents IOCTL_STORAGE_PROTOCOL_COMMAND for
//     vendor-specific commands only, says standard admin commands should
//     not be sent through it, and stornvme blocks commands the drive's
//     Command Effects Log does not describe ("Working with NVMe drives",
//     learn.microsoft.com/windows/win32/fileio/working-with-nvme-devices).
//     smartctl, which has a pass-through variant for self-tests, starts
//     them instead.

func nativeSelfTestOps() selfTestOps {
	return selfTestOps{status: selfTestStatusWindows, canStart: canStartWindows, start: selfTestStartWindows}
}

func physicalDrive(path string) bool {
	return strings.HasPrefix(strings.ToLower(path), `\\.\physicaldrive`)
}

// busOf asks the storage stack for the device's bus (answered from what
// the class driver read at start-up: nothing reaches the drive).
func busOf(hd windows.Handle) string {
	b, err := storageQuery(hd, propStorageDevice, 1024)
	if err != nil {
		return ""
	}
	var h Health
	return applyDescriptor(&h, b)
}

func canStartWindows(dev Device, p Protocol) bool {
	return physicalDrive(dev.Path) && p == ProtocolATA
}

func selfTestStatusWindows(dev Device) (SelfTestStatus, error) {
	st := SelfTestStatus{Device: dev.Path, Protocol: ProtocolUnknown, Progress: -1, Log: []SelfTestEntry{}}
	if !physicalDrive(dev.Path) {
		return st, errSelfTestUnsupported
	}
	hd, err := openDevice(dev.Path, noAccess)
	if err != nil {
		return st, err
	}
	defer func() { _ = windows.CloseHandle(hd) }()
	bus := busOf(hd)
	switch bus {
	case "NVMe":
		st.Protocol = ProtocolNVMe
	case "SATA", "ATA":
		st.Protocol = ProtocolATA
	}
	if on, ok := devicePowerOn(hd); ok && !on {
		st.Asleep = true
		st.note(ErrAsleep.Error())
		return st, nil
	}
	if bus == "NVMe" {
		return nvmeSelfTestWindows(st, dev.Path, hd)
	}
	return ataSelfTestWindows(st, dev, hd, bus == "USB")
}

func nvmeSelfTestWindows(st SelfTestStatus, path string, hd windows.Handle) (SelfTestStatus, error) {
	var logb []byte
	if _, err := withAccess(path, hd, func(x windows.Handle) (err error) {
		logb, err = protocolQuery(x, protocolTypeNVMe, dataTypeLogPage, nvmeLogSelfTest, 0, nvmeSelfTestLogSize)
		return err
	}); err != nil {
		if errors.Is(err, errNeedsAdmin) {
			st.NeedsAdmin = true
			return st, nil
		}
		// The driver does not hand out this log: smartctl may.
		return st, errSelfTestUnsupported
	}
	l, err := parseNVMeSelfTestLog(logb)
	if err != nil {
		return st, err
	}
	st.Known, st.Supported = true, true
	st.Running, st.RunningKind, st.Progress, st.Log = l.running, l.kind, l.progress, l.entries
	st.ShortMinutes = nvmeShortMinutes
	var id []byte
	if _, err := withAccess(path, hd, func(x windows.Handle) (err error) {
		id, err = protocolQuery(x, protocolTypeNVMe, dataTypeIdentify, nvmeIdentifyCNSCtl, 0, nvmeIdentifySize)
		return err
	}); err == nil {
		if ok, ext, err := nvmeSelfTestCaps(id); err == nil {
			st.Supported = ok
			st.ExtendedMinutes = ext
		}
	}
	var smart []byte
	if _, err := withAccess(path, hd, func(x windows.Handle) (err error) {
		smart, err = protocolQuery(x, protocolTypeNVMe, dataTypeLogPage, nvmeLogSMART, 0, nvmeSMARTLogSize)
		return err
	}); err == nil {
		if l, err := ParseNVMeSMARTLog(smart); err == nil {
			st.PowerOnHours = new(int64(min(l.PowerOnHours, 1<<62)))
		}
	}
	return st, nil
}

func ataSelfTestWindows(st SelfTestStatus, dev Device, hd windows.Handle, usb bool) (SelfTestStatus, error) {
	rh, err := openDevice(dev.Path, rwAccess)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			// Nothing else is asked: unelevated, a disk in standby could
			// not be told apart, and SMART needs this handle anyway.
			st.NeedsAdmin = true
			return st, nil
		}
		return st, err
	}
	defer func() { _ = windows.CloseHandle(rh) }()
	mode, err := ataCheckPowerMode(rh)
	known := err == nil
	if !known && usb {
		// A USB bridge takes ATA commands wrapped in SCSI (SAT) instead.
		mode, known = satPowerMode(scsiTransport(rh))
	}
	asleep, proceed := selfTestPowerGate(mode, known, func() bool {
		// The driver gave no usable answer (RST or RAID echoing the
		// input, a bridge): a hard disk is read only while in use.
		return !mayRotate(dev) || diskActivity.awake(dev.Path, func() (ioCounters, error) { return diskCounters(hd) }, time.Sleep)
	})
	if asleep {
		st.Protocol = ProtocolATA
		st.Asleep = true
		st.note(ErrAsleep.Error())
		return st, nil
	}
	if !proceed {
		return powerUnknownStatus(st), nil
	}
	data, _, err := ataCommand(rh, ataCmdSMART, [5]byte{ataSMARTReadData, 1, 1, ataSMARTSignatureMid, ataSMARTSignatureHi}, true)
	if err != nil {
		// Not through this driver (RAID, SAS, USB bridges): smartctl may
		// know a way.
		return st, errSelfTestUnsupported
	}
	st.Protocol = ProtocolATA
	if err := applyATASelfTestData(&st, data); err != nil {
		return st, err
	}
	if logb, _, err := ataCommand(rh, ataCmdSMART, ataReadLogRegisters(ataLogSelfTest), true); err == nil {
		applyATASelfTestLog(&st, logb)
	} else {
		st.note("The self-test log could not be read: " + err.Error())
	}
	return st, nil
}

func selfTestStartWindows(dev Device, kind SelfTestKind) error {
	regs, err := ataSelfTestRegisters(kind)
	if err != nil {
		return err
	}
	if !physicalDrive(dev.Path) {
		return errSelfTestUnsupported
	}
	hd, err := openDevice(dev.Path, noAccess)
	if err != nil {
		return err
	}
	bus := busOf(hd)
	_ = windows.CloseHandle(hd)
	if bus == "NVMe" {
		return errSelfTestUnsupported
	}
	rh, err := openDevice(dev.Path, rwAccess)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return ErrSelfTestNeedsAdmin
		}
		return err
	}
	defer func() { _ = windows.CloseHandle(rh) }()
	_, _, err = ataCommand(rh, ataCmdSMART, regs, false)
	if errors.Is(err, errNoRegisters) {
		// The driver did not hand the registers back: the command went
		// through, its outcome shows in the status.
		return nil
	}
	return err
}

// satPowerMode asks the drive behind send CHECK POWER MODE through SAT;
// ok is false when no usable answer came back.
func satPowerMode(send satTransport) (mode byte, ok bool) {
	s := &satSession{send: send}
	_, regs, err := s.do(satCheckPower)
	if err != nil {
		return 0, false
	}
	return powerModeOfRegs(regs)
}
