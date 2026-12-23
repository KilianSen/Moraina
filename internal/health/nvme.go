package health

import (
	"encoding/binary"
	"errors"
	"math"
)

// NVMe log page and Identify sizes and offsets (NVM Express Base
// Specification 2.0, Figure 207 "SMART / Health Information Log Page" and
// Figure 275 "Identify Controller Data Structure").
const (
	nvmeLogSMART       = 0x02
	nvmeSMARTLogSize   = 512
	nvmeIdentifySize   = 4096
	nvmeIdentifyCNSCtl = 1
	// A data unit is 1000 units of 512 bytes.
	nvmeDataUnit = 512 * 1000
	kelvinOffset = 273
)

// NVMe critical warning bits.
const (
	NVMeWarnSpare       = 1 << 0 // available spare below threshold
	NVMeWarnTemperature = 1 << 1 // temperature over or under a threshold
	NVMeWarnReliability = 1 << 2 // reliability degraded by media or internal errors
	NVMeWarnReadOnly    = 1 << 3 // media placed in read only mode
	NVMeWarnBackup      = 1 << 4 // volatile memory backup device failed
	NVMeWarnPMR         = 1 << 5 // persistent memory region read only or unreliable
)

// NVMeSMARTLog is the SMART / Health Information log page (02h).
type NVMeSMARTLog struct {
	CriticalWarning int
	// Temperature is the composite temperature in °C.
	Temperature     int
	AvailableSpare  int
	SpareThreshold  int
	PercentUsed     int
	DataUnitsRead   uint64
	DataUnitsWrite  uint64
	HostReads       uint64
	HostWrites      uint64
	BusyMinutes     uint64
	PowerCycles     uint64
	PowerOnHours    uint64
	UnsafeShutdowns uint64
	MediaErrors     uint64
	ErrorLogEntries uint64
	WarningTempMin  uint32
	CriticalTempMin uint32
	// Sensors are temperature sensors 1-8 in °C (only those reported).
	Sensors []int
}

var errShortNVMe = errors.New("short NVMe data")

// ParseNVMeSMARTLog decodes the 512-byte SMART / Health log page.
func ParseNVMeSMARTLog(b []byte) (NVMeSMARTLog, error) {
	if len(b) < nvmeSMARTLogSize {
		return NVMeSMARTLog{}, errShortNVMe
	}
	l := NVMeSMARTLog{
		CriticalWarning: int(b[0]),
		Temperature:     kelvin(binary.LittleEndian.Uint16(b[1:])),
		AvailableSpare:  int(b[3]),
		SpareThreshold:  int(b[4]),
		PercentUsed:     int(b[5]),
		DataUnitsRead:   u128(b[32:]),
		DataUnitsWrite:  u128(b[48:]),
		HostReads:       u128(b[64:]),
		HostWrites:      u128(b[80:]),
		BusyMinutes:     u128(b[96:]),
		PowerCycles:     u128(b[112:]),
		PowerOnHours:    u128(b[128:]),
		UnsafeShutdowns: u128(b[144:]),
		MediaErrors:     u128(b[160:]),
		ErrorLogEntries: u128(b[176:]),
		WarningTempMin:  binary.LittleEndian.Uint32(b[192:]),
		CriticalTempMin: binary.LittleEndian.Uint32(b[196:]),
	}
	for i := range 8 {
		if k := binary.LittleEndian.Uint16(b[200+2*i:]); k != 0 {
			l.Sensors = append(l.Sensors, kelvin(k))
		}
	}
	return l, nil
}

// NVMeIdentify is what Identify Controller tells about the drive.
type NVMeIdentify struct {
	Serial   string
	Model    string
	Firmware string
	// WarningTemp and CriticalTemp in °C, 0 when not reported.
	WarningTemp  int
	CriticalTemp int
	// Capacity is the total NVM capacity in bytes (0 if not reported).
	Capacity uint64
}

// ParseNVMeIdentify decodes the 4096-byte Identify Controller structure.
func ParseNVMeIdentify(b []byte) (NVMeIdentify, error) {
	if len(b) < 512 {
		return NVMeIdentify{}, errShortNVMe
	}
	id := NVMeIdentify{
		Serial:   cleanString(string(b[4:24])),
		Model:    cleanString(string(b[24:64])),
		Firmware: cleanString(string(b[64:72])),
		Capacity: u128(b[280:]),
	}
	if k := binary.LittleEndian.Uint16(b[266:]); k != 0 {
		id.WarningTemp = kelvin(k)
	}
	if k := binary.LittleEndian.Uint16(b[268:]); k != 0 {
		id.CriticalTemp = kelvin(k)
	}
	return id, nil
}

// u128 reads a little-endian 128-bit counter, saturated to 63 bits.
func u128(b []byte) uint64 {
	if len(b) < 16 {
		return 0
	}
	lo, hi := binary.LittleEndian.Uint64(b), binary.LittleEndian.Uint64(b[8:])
	if hi != 0 || lo > math.MaxInt64 {
		return math.MaxInt64
	}
	return lo
}

func kelvin(k uint16) int { return int(k) - kelvinOffset }

// applyNVMeLog fills h from a SMART / Health log page.
func applyNVMeLog(h *Health, l NVMeSMARTLog) {
	h.Protocol = ProtocolNVMe
	if l.Temperature > -kelvinOffset {
		h.Temperature = new(l.Temperature)
	}
	h.AvailableSpare = new(l.AvailableSpare)
	h.AvailableSpareThreshold = new(l.SpareThreshold)
	h.PercentUsed = new(l.PercentUsed)
	h.WearSource = "nvme"
	h.CriticalWarning = new(l.CriticalWarning)
	h.DataRead = new(dataUnits(l.DataUnitsRead))
	h.DataWritten = new(dataUnits(l.DataUnitsWrite))
	h.PowerCycles = new(int64(l.PowerCycles))
	h.PowerOnHours = new(int64(l.PowerOnHours))
	h.UnsafeShutdowns = new(int64(l.UnsafeShutdowns))
	h.MediaErrors = new(int64(l.MediaErrors))
	h.ErrorLogEntries = new(int64(l.ErrorLogEntries))
	h.SmartPassed = new(nvmePassed(l.CriticalWarning))
}

// nvmePassed is the drive's verdict from its critical warning bits. Any bit
// fails it (smartctl's verdict) except the temperature bit: a drive too hot
// or too cold now is not failing; that is reported as a temperature
// warning.
func nvmePassed(cw int) bool { return cw&^NVMeWarnTemperature == 0 }

// applyNVMeIdentify fills h's identity from Identify Controller.
func applyNVMeIdentify(h *Health, id NVMeIdentify) {
	h.Protocol = ProtocolNVMe
	if id.Model != "" {
		h.Model = id.Model
	}
	if id.Serial != "" {
		h.Serial = id.Serial
	}
	if id.Firmware != "" {
		h.Firmware = id.Firmware
	}
	if id.Capacity > 0 && h.Capacity == 0 && id.Capacity <= math.MaxInt64 {
		h.Capacity = int64(id.Capacity)
	}
	if id.WarningTemp > 0 {
		h.TempWarning = new(id.WarningTemp)
	}
	if id.CriticalTemp > 0 {
		h.TempCritical = new(id.CriticalTemp)
	}
}

// dataUnits converts a count of NVMe data units to bytes, saturating.
func dataUnits(n uint64) int64 {
	if n > math.MaxInt64/nvmeDataUnit {
		return math.MaxInt64
	}
	return int64(n * nvmeDataUnit)
}
