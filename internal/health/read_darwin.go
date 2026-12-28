package health

// readNative has little to ask on macOS (see the package comment): the
// drive's identity from the IORegistry (see ioreg_identity.go), and
// diskutil's SMART verdict (read with the drive's other details by package
// drive), the drive's own overall verdict. smartctl does the rest, only
// while a disk that may rotate is in use (see macPowerGate).
func readNative(dev Device) Health {
	h := Health{Device: dev.Path, Protocol: ProtocolUnknown}
	d, _ := macDiskIdentity(dev.Path, runIoreg)
	applyMacIdentity(&h, d)
	applyMacSMARTStatus(&h, dev.Info.SMARTStatus)
	macPowerGate(&h, dev, func(dev Device) bool { return macDiskAwake(macCountersDevice(dev, d)) })
	return h
}
