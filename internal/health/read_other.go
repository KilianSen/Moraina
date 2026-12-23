//go:build !windows && !linux

package health

import "runtime"

// readNative has nothing to ask on macOS (see the package comment) and the
// BSDs: smartctl does it all.
func readNative(dev Device) Health {
	h := Health{Device: dev.Path, Protocol: ProtocolUnknown}
	if runtime.GOOS == "darwin" {
		h.note("macOS gives drive health only to smartctl (smartmontools).")
	}
	return h
}
