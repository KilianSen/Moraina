//go:build !windows && !linux && !darwin

package health

// readNative has nothing to ask on the BSDs: smartctl does it all.
func readNative(dev Device) Health {
	return Health{Device: dev.Path, Protocol: ProtocolUnknown}
}
