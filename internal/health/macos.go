package health

import "strings"

// smartctl's -n standby does nothing on macOS: CHECK POWER MODE is not
// passed through (smartmontools' os_darwin.cpp answers ENOTSUP and smartctl
// prints "CHECK POWER MODE not implemented, ignoring -n option"), so
// smartctl reads, and spins up, a disk in standby. A disk that may rotate
// is handed to smartctl only while its I/O counters show it in use (see
// macDiskAwake).

// macPowerGate marks a disk that may rotate and is not known to be awake
// (awake: from its I/O counters) as one whose power mode is unknown, so
// that Read leaves smartctl off it.
func macPowerGate(h *Health, dev Device, awake func(Device) bool) {
	if !mayRotate(dev) || IsVirtual(dev) || awake(dev) {
		return
	}
	h.powerUnknown = true
	h.method("power-state(unknown)")
	if h.HasData() {
		// Read explains only a drive it got nothing from.
		h.note("smartctl was not asked: macOS does not tell whether the disk is spinning, and smartctl could spin it up. It is asked while the disk is in use.")
	}
}

// macSelfTestGate is the native self-test status on macOS: none
// (errSelfTestUnsupported, smartctl is asked) unless the disk may rotate
// and is not known to be awake. Then smartctl is not asked either, and a
// test is started only once the user confirmed it may wake the disk (see
// powerUnknownStatus).
func macSelfTestGate(dev Device, awake func(Device) bool) (SelfTestStatus, error) {
	if !mayRotate(dev) || IsVirtual(dev) || awake(dev) {
		return SelfTestStatus{}, errSelfTestUnsupported
	}
	return powerUnknownStatus(SelfTestStatus{Device: dev.Path, Progress: -1, Log: []SelfTestEntry{}}), nil
}

// applyMacSMARTStatus takes the SMART verdict diskutil reports for a drive
// ("Verified", "Failing", "Not Supported"); it is all macOS shares without
// smartctl. Kept free of build constraints so that its tests run
// everywhere.
func applyMacSMARTStatus(h *Health, status string) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "verified":
		h.SmartPassed = new(true)
		h.Source = SourceNative
		h.method("diskutil-smart-status")
		h.note("macOS shares only the drive's overall SMART verdict; smartctl (smartmontools) reads the details.")
	case "failing":
		h.SmartPassed = new(false)
		h.Source = SourceNative
		h.method("diskutil-smart-status")
		h.note("macOS reports that this drive's SMART status is failing.")
	case "not supported", "":
		h.note("macOS gives drive health only to smartctl (smartmontools): this drive reports no SMART status to macOS itself.")
	default:
		h.note("macOS reports the SMART status \"" + status + "\"; smartctl (smartmontools) reads the details.")
	}
}
