// Package health reads how a storage device is doing: its SMART or NVMe
// health data (temperature, power-on hours, data written, wear, error
// counters, the drive's own verdict) and keeps a slow history of it.
//
// Each OS is asked in its own way, without administrator rights where it
// can be done:
//   - Windows: IOCTL_STORAGE_QUERY_PROPERTY on \\.\PhysicalDriveN opened
//     with no access rights answers the device descriptor (model, serial,
//     firmware), the temperature, and for NVMe drives the SMART / Health
//     log page and Identify Controller (StorageDeviceProtocolSpecificProperty).
//     ATA SMART (IOCTL_ATA_PASS_THROUGH) needs a handle opened for reading
//     and writing, which only an administrator gets.
//   - Linux: sysfs gives model, serial, firmware and capacity, and hwmon
//     the temperature of NVMe drives (and of SATA drives with the drivetemp
//     module) to every user; the NVMe log page (NVME_IOCTL_ADMIN_CMD) needs
//     root. ATA SMART is left to smartctl.
//   - macOS: smartctl only. The SMART data of internal Apple SSDs is behind
//     the private IONVMeFamily user client and ATA SMART behind the IOKit
//     SMARTLib plugin, both COM-style IOKit interfaces that would need cgo;
//     smartmontools implements both and is one brew install away.
//
// Everywhere, smartctl (smartmontools) fills in what the native readers did
// not get, if it is installed. Nothing here writes to a device.
package health

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"diskvis/internal/drive"
)

// Protocol is how the device is spoken to.
type Protocol string

// The protocols.
const (
	ProtocolUnknown Protocol = "unknown"
	ProtocolNVMe    Protocol = "nvme"
	ProtocolATA     Protocol = "ata"
	ProtocolSCSI    Protocol = "scsi"
)

// Sources of the data.
const (
	SourceNone     = ""
	SourceNative   = "native"
	SourceSmartctl = "smartctl"
	SourceBoth     = "native+smartctl"
)

// Attribute is one row of the ATA SMART attribute table.
type Attribute struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Value  int    `json:"value"`
	Worst  int    `json:"worst"`
	Thresh int    `json:"thresh"`
	Raw    int64  `json:"raw"`
	// RawString is the raw value as smartctl formats it ("34 (Min/Max
	// 20/51)"), "" from the native reader.
	RawString string `json:"rawString,omitempty"`
	// Failing: the normalized value is at or below the threshold now.
	Failing bool `json:"failing,omitempty"`
}

// Health is what is known about one physical device. Pointer fields are
// nil when the device did not tell.
type Health struct {
	// Device is the OS name of the device: \\.\PhysicalDrive0,
	// /dev/nvme0n1, disk0.
	Device string `json:"device"`
	// ID identifies the device across restarts and device renumbering: a
	// hash of its model and serial number (see DeviceID).
	ID       string   `json:"id"`
	Protocol Protocol `json:"protocol"`
	Model    string   `json:"model"`
	// Serial is the serial number. It is shown to the user but never
	// logged nor written to a file.
	Serial   string `json:"serial"`
	Firmware string `json:"firmware"`
	// Capacity in bytes, 0 if unknown.
	Capacity int64 `json:"capacity"`

	// Temperature now, in °C; TempWarning and TempCritical are the
	// device's own limits (NVMe WCTEMP / CCTEMP, or what Windows reports).
	Temperature  *int `json:"temperature"`
	TempWarning  *int `json:"tempWarning"`
	TempCritical *int `json:"tempCritical"`

	PowerOnHours    *int64 `json:"powerOnHours"`
	PowerCycles     *int64 `json:"powerCycles"`
	UnsafeShutdowns *int64 `json:"unsafeShutdowns"`
	// DataRead and DataWritten are the host's reads and writes, in bytes.
	DataRead    *int64 `json:"dataRead"`
	DataWritten *int64 `json:"dataWritten"`

	// PercentUsed is how much of the rated endurance is used: NVMe's
	// Percentage Used (may exceed 100), or for ATA SSDs 100 minus a
	// vendor's wear attribute, or the device statistics' endurance
	// indicator. WearSource says which.
	PercentUsed *int   `json:"percentUsed"`
	WearSource  string `json:"wearSource"`

	// NVMe only.
	AvailableSpare          *int   `json:"availableSpare"`
	AvailableSpareThreshold *int   `json:"availableSpareThreshold"`
	CriticalWarning         *int   `json:"criticalWarning"`
	MediaErrors             *int64 `json:"mediaErrors"`
	ErrorLogEntries         *int64 `json:"errorLogEntries"`

	// ATA only: attributes 5, 197, 198 and 199.
	Reallocated   *int64 `json:"reallocated"`
	Pending       *int64 `json:"pending"`
	Uncorrectable *int64 `json:"uncorrectable"`
	CRCErrors     *int64 `json:"crcErrors"`

	// SmartPassed is the drive's own overall verdict; nil if not read.
	SmartPassed *bool `json:"smartPassed"`

	// Source says who gave the data: "native", "smartctl", both, or ""
	// when nothing beyond the identity could be read.
	Source     string      `json:"source"`
	Attributes []Attribute `json:"attributes"`

	// Virtual: a virtual disk (a VM's, WSL's, a disk image) whose physical
	// drive is the host's to check.
	Virtual bool `json:"virtual"`
	// NeedsAdmin: more could be read as administrator (root).
	NeedsAdmin bool `json:"needsAdmin"`
	// Smartctl is the smartctl used, "" if none was found.
	Smartctl string `json:"smartctl"`
	// Asleep: the disk was in standby and smartctl left it asleep.
	Asleep bool `json:"asleep"`
	// Notes say what could not be read and why.
	Notes []string `json:"notes"`
	// Methods lists the ways of reading that worked, for diagnosis
	// ("nvme-log(no access)", "smartctl").
	Methods []string `json:"methods"`
}

// Device is a physical device to read.
type Device struct {
	// Path is the OS device: \\.\PhysicalDrive0, /dev/sda, disk0.
	Path string
	// Info is what package drive knows about it.
	Info drive.Info
}

// ErrUnsupported is returned where there is no native way to ask.
var ErrUnsupported = errors.New("drive health is not available natively on this system")

// errNeedsAdmin marks a native read the OS refused for lack of rights.
var errNeedsAdmin = errors.New("needs administrator rights")

// HasData reports whether anything beyond the identity was read.
func (h *Health) HasData() bool {
	return h.Temperature != nil || h.PowerOnHours != nil || h.PercentUsed != nil ||
		h.SmartPassed != nil || len(h.Attributes) > 0 || h.DataWritten != nil
}

// complete reports whether the native reader got the full health data, so
// that smartctl is not needed.
func (h *Health) complete() bool {
	switch h.Protocol {
	case ProtocolNVMe:
		return h.PercentUsed != nil && h.AvailableSpare != nil
	case ProtocolATA:
		return len(h.Attributes) > 0 && h.SmartPassed != nil
	case ProtocolSCSI, ProtocolUnknown:
	}
	return false
}

func (h *Health) note(s string) {
	if !slices.Contains(h.Notes, s) {
		h.Notes = append(h.Notes, s)
	}
}

func (h *Health) method(s string) {
	if !slices.Contains(h.Methods, s) {
		h.Methods = append(h.Methods, s)
	}
}

// DeviceID returns a stable identifier for a device from its model and
// serial number: the serial itself never appears in it. Without a serial
// the OS device name stands in, which is stable only until devices are
// renumbered.
func DeviceID(model, serial, device string) string {
	model = strings.Join(strings.Fields(model), " ")
	serial = strings.TrimSpace(serial)
	key := model + "\x00" + serial
	if serial == "" {
		key = model + "\x00dev:" + strings.ToLower(device)
	}
	sum := sha256.Sum256([]byte(key))
	return "d" + hex.EncodeToString(sum[:8])
}

// cleanString trims an identity string from a device: NULs, padding.
func cleanString(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
