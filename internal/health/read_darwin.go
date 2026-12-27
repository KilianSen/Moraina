package health

// readNative has little to ask on macOS (see the package comment):
// diskutil's SMART verdict (read with the drive's other details by package
// drive) is the drive's own overall verdict, and smartctl does the rest,
// only while a disk that may rotate is in use (see macPowerGate).
func readNative(dev Device) Health {
	h := Health{Device: dev.Path, Protocol: ProtocolUnknown}
	applyMacSMARTStatus(&h, dev.Info.SMARTStatus)
	macPowerGate(&h, dev, macDiskAwake)
	return h
}
