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
//     root, and so does ATA SMART, read through SCSI ATA PASS-THROUGH
//     (SG_IO, see sat.go) from SATA disks (libata translates it) and disks
//     in USB enclosures.
//   - USB enclosures: the bridge is named by its USB vendor and product ID
//     (sysfs; the Plug and Play tree on Windows). USB-to-SATA bridges take
//     SAT (ATA PASS-THROUGH, sent on Windows through IOCTL_SCSI_PASS_THROUGH
//     as administrator); USB-to-NVMe bridges (JMicron, Realtek, ASMedia)
//     pass NVMe commands only through vendor commands, left to smartctl
//     with the matching -d type (see usbbridge.go).
//   - RAID and Storage Spaces: the members of a Linux md array (or LVM
//     across disks) are read one by one; Windows' storage management (WMI)
//     lists the physical disks of a Storage Spaces virtual disk and gives
//     its own verdict, and as administrator its reliability counters, for
//     disks the native reader got little from (see wmi_windows.go). A RAID
//     controller's volume is reported as such.
//   - macOS: the IORegistry gives model and serial (ioreg_identity.go),
//     diskutil the overall SMART verdict, smartctl the rest (for
//     a disk that may rotate only while its I/O counters, the IORegistry's
//     block storage statistics, show it in use: smartctl's -n standby does
//     nothing there, see macos.go). The SMART data of internal Apple SSDs
//     is behind the IONVMeFamily SMART plugin and ATA SMART behind the
//     IOKit SMARTLib plugin, COM-style plugin interfaces called through
//     function tables. Reached without
//     cgo (purego), a wrong table offset would crash the app, and there is
//     no Mac to test on; smartmontools implements both and is one brew
//     install away.
//
// Everywhere, smartctl (smartmontools) fills in what the native readers did
// not get, if it is installed. Nothing here writes data to a device: the
// only commands that are not reads start or abort a drive's own self-test
// (selftest.go), and only when the user asks.
package health

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"moraina/internal/drive"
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
	// Model is the model the OS reports, read without reaching the drive:
	// for a disk in a USB enclosure, often the enclosure's. It names the
	// drive in its ID, so that the ID stays the same asleep and awake.
	Model string `json:"model"`
	// DriveModel is the drive's own model, from IDENTIFY DEVICE or
	// smartctl, when the drive was read; "" otherwise. It is the better
	// name to show.
	DriveModel string `json:"driveModel"`
	// Serial is the serial number. It is never logged nor written to a
	// file, and not sent to the frontend with the rest: the user asks for
	// it (DriveSerial) when they want to see it.
	Serial string `json:"-"`
	// HasSerial says there is a serial number to ask for.
	HasSerial bool   `json:"hasSerial"`
	Firmware  string `json:"firmware"`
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

	// ATA only: attributes 5, 197, 198 (offline uncorrectable sectors)
	// and 199.
	Reallocated   *int64 `json:"reallocated"`
	Pending       *int64 `json:"pending"`
	Uncorrectable *int64 `json:"uncorrectable"`
	CRCErrors     *int64 `json:"crcErrors"`
	// ReportedUncorrectable is the number of errors the drive could not
	// correct and reported to the host: attribute 187 or the Device
	// Statistics' "Number of Reported Uncorrectable Errors". Not the same
	// as Uncorrectable (198), which counts sectors its own scan found.
	ReportedUncorrectable *int64 `json:"reportedUncorrectable"`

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
	// SmartctlRefused is a smartctl that is installed but was not used
	// because Moraina runs as root and a user can change it or its folder
	// (Homebrew's, see FindSmartctl); "" otherwise.
	SmartctlRefused string `json:"smartctlRefused"`
	// Asleep: the disk was in standby (or the system had powered it
	// down) and was left asleep rather than woken up to read it.
	Asleep bool `json:"asleep"`
	// NotWoken: the disk may be in standby and could not be asked without
	// the risk of waking it, so it was not read: a hard disk, unelevated
	// on Windows, that showed no recent activity (see readNative).
	NotWoken bool `json:"notWoken"`
	// StaleAt is set (Unix seconds) when the figures are not from this
	// reading but carried over from the last one that had any, because the
	// drive was asleep or did not answer now; 0 for a fresh reading.
	StaleAt int64 `json:"staleAt"`
	// Notes say what could not be read and why.
	Notes []string `json:"notes"`
	// Methods lists the ways of reading that worked, for diagnosis
	// ("nvme-log(no access)", "smartctl").
	Methods []string `json:"methods"`

	// dataFromAttrs: DataWritten / DataRead come from the native reader's
	// attributes 241 / 242 rather than the Device Statistics, so a value
	// from smartctl, which knows each vendor's unit, replaces them.
	dataFromAttrs bool
	// bridge is the USB bridge the drive sits behind, if any; behind says
	// what keeps its health from being read (see coverage.go), "" if
	// nothing known does.
	bridge Bridge
	behind string
	// powerUnknown: the native reader could not learn the drive's power
	// mode, so it sent nothing that could spin it up (see satRead).
	powerUnknown bool
	// osSerial is the serial number the OS reported without reaching the
	// drive, if hasOSIdentity: the one the ID is made from (see finish),
	// as Serial may be the drive's own, read only while it is awake.
	osSerial      string
	hasOSIdentity bool
}

// osIdentity records Model and Serial, just read from the OS without
// reaching the drive, as the drive's identity.
func (h *Health) osIdentity() {
	h.osSerial, h.hasOSIdentity = h.Serial, true
}

// Name is the name to show for the drive: its own model if it was read,
// else the OS's.
func (h *Health) Name() string {
	if h.DriveModel != "" {
		return h.DriveModel
	}
	return h.Model
}

// Device is a physical device to read.
type Device struct {
	// Path is the OS device: \\.\PhysicalDrive0, /dev/sda, disk0.
	Path string
	// Info is what package drive knows about it.
	Info drive.Info
	// Member names the array or pool the device is a member of ("md0",
	// "Storage Spaces pool Pool1"), "" if none: its volumes lie on all of
	// that array's members.
	Member string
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
		// Without the Device Statistics, the data written and read come
		// from attributes 241/242 at best, whose unit only smartctl's
		// drive database knows: smartctl is still worth asking.
		return len(h.Attributes) > 0 && h.SmartPassed != nil && slices.Contains(h.Methods, methodDeviceStats)
	case ProtocolSCSI, ProtocolUnknown:
	}
	return false
}

// methodDeviceStats is the method name of the ATA Device Statistics log.
const methodDeviceStats = "ata-device-statistics"

// CarryOver returns prev, the last reading of a drive that had figures,
// for a drive that gave none now (cur: asleep, not woken, or it did not
// answer), so that its figures stay on screen marked as stale (StaleAt is
// when prev was read, Unix seconds). cur's state (Asleep, NotWoken, notes,
// the smartctl used) is kept. If cur has figures, or prev is of another
// drive (another model as the OS reports it), cur is returned as it is.
func CarryOver(cur, prev Health, prevAt int64) Health {
	if cur.HasData() || !prev.HasData() || (cur.Model != "" && prev.Model != "" && cur.Model != prev.Model) {
		return cur
	}
	out := prev
	if out.StaleAt == 0 {
		out.StaleAt = prevAt
	}
	out.Device = cur.Device
	out.Asleep = cur.Asleep
	out.NotWoken = cur.NotWoken
	out.Smartctl = cur.Smartctl
	out.SmartctlRefused = cur.SmartctlRefused
	out.NeedsAdmin = cur.NeedsAdmin
	out.Notes = slices.Clone(cur.Notes)
	out.Methods = slices.Clone(cur.Methods)
	if cur.Asleep || cur.NotWoken {
		out.note("The figures are from when the disk was last awake.")
	} else {
		out.note("The figures are from the last reading that worked.")
	}
	return out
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
