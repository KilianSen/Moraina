package health

import "strings"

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
