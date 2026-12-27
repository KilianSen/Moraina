package health

import (
	"math"
	"strconv"
	"strings"

	"moraina/internal/drive"
)

// Reading the MSFT_PhysicalDisk and MSFT_StorageReliabilityCounter objects
// of Windows' storage management (see wmi_windows.go), from the property
// maps WMI gives: kept free of build constraints so that its tests run
// everywhere. Scripting WMI hands numbers over as various integer types,
// and 64-bit ones as strings.

// wmiString reads a string property.
func wmiString(p map[string]any, name string) string {
	switch v := p[name].(type) {
	case string:
		return strings.TrimSpace(v)
	case nil:
		return ""
	default:
		if n, ok := wmiInt(p, name); ok {
			return strconv.FormatInt(n, 10)
		}
	}
	return ""
}

// wmiInt reads an integer property.
func wmiInt(p map[string]any, name string) (int64, bool) {
	return anyInt(p[name])
}

func anyInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int8:
		return int64(n), true
	case int16:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	case uint8:
		return int64(n), true
	case uint16:
		return int64(n), true
	case uint32:
		return int64(n), true
	case uint64:
		if n > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	case uint:
		if uint64(n) > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return i, err == nil
	}
	return 0, false
}

// wmiInts reads an integer array property.
func wmiInts(p map[string]any, name string) []int64 {
	var out []int64
	switch a := p[name].(type) {
	case []any:
		for _, v := range a {
			if n, ok := anyInt(v); ok {
				out = append(out, n)
			}
		}
	default:
		if n, ok := anyInt(a); ok {
			out = append(out, n)
		}
	}
	return out
}

// MSFT_PhysicalDisk HealthStatus values.
const (
	wmiHealthy   = 0
	wmiWarning   = 1
	wmiUnhealthy = 2
)

// operationalStatus names the MSFT_PhysicalDisk OperationalStatus values
// worth telling the user.
var operationalStatus = map[int64]string{
	3: "degraded", 5: "predictive failure", 6: "error", 7: "non-recoverable error",
	12: "no contact", 13: "lost communication", 0xD012: "transient error", 0xD013: "failed media",
	0xD011: "not usable", 0xD010: "in maintenance",
}

// applyPhysicalDisk takes Windows' health verdict and the identity from an
// MSFT_PhysicalDisk. Healthy is only noted: Windows says it of drives it
// cannot check, too. Unhealthy or a predicted failure counts as the
// drive's verdict.
func applyPhysicalDisk(h *Health, p map[string]any) {
	str := func(dst *string, name string) {
		if *dst == "" {
			*dst = cleanString(wmiString(p, name))
		}
	}
	str(&h.Model, "FriendlyName")
	str(&h.Serial, "SerialNumber")
	str(&h.Firmware, "FirmwareVersion")
	if h.Capacity == 0 {
		if n, ok := wmiInt(p, "Size"); ok && n > 0 {
			h.Capacity = n
		}
	}
	var states []string
	predicted := false
	for _, s := range wmiInts(p, "OperationalStatus") {
		if name, ok := operationalStatus[s]; ok {
			states = append(states, name)
		}
		if s == 5 {
			predicted = true
		}
	}
	status, ok := wmiInt(p, "HealthStatus")
	if !ok {
		return
	}
	h.method("storage-management")
	switch {
	case status == wmiUnhealthy || predicted:
		h.SmartPassed = new(false)
		h.note("Windows reports this drive as unhealthy" + statesText(states) + ".")
	case status == wmiWarning:
		h.note("Windows reports a warning for this drive" + statesText(states) + ".")
	case status == wmiHealthy:
		h.note("Windows reports this drive as healthy (its own check, without the details).")
	}
}

func statesText(states []string) string {
	if len(states) == 0 {
		return ""
	}
	return " (" + strings.Join(states, ", ") + ")"
}

// applyReliability takes the figures of an MSFT_StorageReliabilityCounter
// that h lacks: temperature (°C, 0 when not reported), wear (percent of
// the rated endurance used), power-on hours and the uncorrected errors.
func applyReliability(h *Health, p map[string]any) bool {
	got := false
	if t, ok := wmiInt(p, "Temperature"); ok && t > 0 && t < 200 && h.Temperature == nil {
		h.Temperature = new(int(t))
		got = true
	}
	if n, ok := wmiInt(p, "PowerOnHours"); ok && n > 0 && h.PowerOnHours == nil {
		h.PowerOnHours = new(n)
		got = true
	}
	// Zeros are also what a driver that fills in nothing gives: wear 0 and
	// error counts are taken only with another figure beside them.
	if w, ok := wmiInt(p, "Wear"); ok && w >= 0 && w <= 255 && h.PercentUsed == nil && (w > 0 || got) {
		h.PercentUsed = new(int(w))
		h.WearSource = "windows-reliability-counter"
		got = true
	}
	r, rok := wmiInt(p, "ReadErrorsUncorrected")
	w, wok := wmiInt(p, "WriteErrorsUncorrected")
	if got && (rok || wok) && r >= 0 && w >= 0 {
		if h.Protocol == ProtocolNVMe {
			if h.MediaErrors == nil {
				h.MediaErrors = new(r + w)
			}
		} else if h.ReportedUncorrectable == nil {
			h.ReportedUncorrectable = new(r + w)
		}
	}
	return got
}

// spacesMemberProps is the member disk an MSFT_PhysicalDisk describes; ok
// is false without a disk number to read it by.
func spacesMemberProps(p map[string]any, virtualDisk string) (Disk, bool) {
	n, err := strconv.ParseUint(wmiString(p, "DeviceId"), 10, 32)
	if err != nil {
		return Disk{}, false
	}
	path := `\\.\PhysicalDrive` + strconv.FormatUint(n, 10)
	info := drive.Info{Kind: drive.KindUnknown, Device: path, Model: cleanString(wmiString(p, "FriendlyName"))}
	if bus, ok := wmiInt(p, "BusType"); ok {
		info.Bus = busTypeNames[bus]
	}
	switch mt, _ := wmiInt(p, "MediaType"); mt {
	case 3:
		info.Kind = drive.KindHDD
	case 4:
		info.Kind = drive.KindSSD
	}
	member := "the Storage Spaces disk"
	if virtualDisk != "" {
		member += " " + virtualDisk
	}
	return Disk{Path: path, Info: info, Member: member}, true
}

// busTypeNames names STORAGE_BUS_TYPE values (as MSFT_PhysicalDisk.BusType
// gives them) like package drive does.
var busTypeNames = map[int64]string{
	1: "SCSI", 2: "ATAPI", 3: "ATA", 7: "USB", 8: "RAID", 10: "SAS", 11: "SATA", 12: "SD", 17: "NVMe",
}
