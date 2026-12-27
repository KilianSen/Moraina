//go:build !windows && !linux

package health

import "runtime"

// readNative has little to ask on macOS (see the package comment) and
// nothing on the BSDs: smartctl does the rest. On macOS, diskutil's SMART
// verdict (read with the drive's other details by package drive) is the
// drive's own overall verdict.
func readNative(dev Device) Health {
	h := Health{Device: dev.Path, Protocol: ProtocolUnknown}
	if runtime.GOOS == "darwin" {
		applyMacSMARTStatus(&h, dev.Info.SMARTStatus)
	}
	return h
}
