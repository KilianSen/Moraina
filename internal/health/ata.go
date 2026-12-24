package health

import (
	"encoding/binary"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// ATA SMART data layout (ATA/ATAPI-8 and the de-facto vendor format every
// drive uses): 512 bytes, a 2-byte revision, then 30 attribute entries of
// 12 bytes (id, 2 flag bytes, normalized value, worst, 6 raw bytes, a
// reserved byte); the thresholds sector has the same entry layout with the
// threshold in the second byte. Byte 511 is a checksum: all 512 bytes add
// up to 0.
const (
	ataSectorSize  = 512
	ataAttrOffset  = 2
	ataAttrSize    = 12
	ataAttrEntries = 30
)

var (
	errShortATA    = errors.New("short ATA data")
	errATAChecksum = errors.New("ATA data checksum mismatch")
)

// attrNames are the usual names of attributes, as smartctl's default
// table has them. Vendors differ for some IDs; the meaning used for the
// health summary is limited to IDs whose meaning is (nearly) universal.
var attrNames = map[int]string{
	1: "Raw_Read_Error_Rate", 2: "Throughput_Performance", 3: "Spin_Up_Time",
	4: "Start_Stop_Count", 5: "Reallocated_Sector_Ct", 7: "Seek_Error_Rate",
	8: "Seek_Time_Performance", 9: "Power_On_Hours", 10: "Spin_Retry_Count",
	11: "Calibration_Retry_Count", 12: "Power_Cycle_Count", 13: "Read_Soft_Error_Rate",
	160: "Uncorrectable_Error_Cnt", 161: "Valid_Spare_Block_Cnt", 163: "Initial_Bad_Block_Count",
	164: "Total_Erase_Count", 165: "Max_Erase_Count", 166: "Min_Erase_Count",
	167: "Average_Erase_Count", 168: "Max_Erase_Count_of_Spec", 169: "Remaining_Lifetime_Perc",
	170: "Available_Reservd_Space", 171: "Program_Fail_Count", 172: "Erase_Fail_Count",
	173: "Ave_Block-Erase_Count", 174: "Unexpect_Power_Loss_Ct", 175: "Program_Fail_Count_Chip",
	176: "Erase_Fail_Count_Chip", 177: "Wear_Leveling_Count", 178: "Used_Rsvd_Blk_Cnt_Chip",
	179: "Used_Rsvd_Blk_Cnt_Tot", 180: "Unused_Rsvd_Blk_Cnt_Tot", 181: "Program_Fail_Cnt_Total",
	182: "Erase_Fail_Count_Total", 183: "Runtime_Bad_Block", 184: "End-to-End_Error",
	187: "Reported_Uncorrect", 188: "Command_Timeout", 189: "High_Fly_Writes",
	190: "Airflow_Temperature_Cel", 191: "G-Sense_Error_Rate", 192: "Power-Off_Retract_Count",
	193: "Load_Cycle_Count", 194: "Temperature_Celsius", 195: "Hardware_ECC_Recovered",
	196: "Reallocated_Event_Count", 197: "Current_Pending_Sector", 198: "Offline_Uncorrectable",
	199: "UDMA_CRC_Error_Count", 200: "Multi_Zone_Error_Rate", 202: "Percent_Lifetime_Remain",
	206: "Flying_Height", 220: "Disk_Shift", 222: "Loaded_Hours", 223: "Load_Retry_Count",
	224: "Load_Friction", 225: "Load_Cycle_Count", 226: "Load-in_Time",
	230: "Head_Amplitude", 231: "SSD_Life_Left", 232: "Available_Reservd_Space",
	233: "Media_Wearout_Indicator", 234: "Thermal_Throttle", 235: "POR_Recovery_Count",
	240: "Head_Flying_Hours", 241: "Total_LBAs_Written", 242: "Total_LBAs_Read",
	246: "Total_Host_Sector_Write", 247: "Host_Program_Page_Count", 248: "Bckgnd_Program_Page_Cnt",
	250: "Read_Error_Retry_Rate", 254: "Free_Fall_Sensor",
}

// AttributeName returns the usual name of an ATA attribute.
func AttributeName(id int) string {
	if n, ok := attrNames[id]; ok {
		return n
	}
	return "Unknown_Attribute"
}

// ParseATASMART decodes SMART READ DATA and, if given (len > 0), SMART
// READ THRESHOLDS into the attribute table. Entries with ID 0 are empty.
func ParseATASMART(data, thresholds []byte) ([]Attribute, error) {
	if len(data) < ataSectorSize {
		return nil, errShortATA
	}
	if !checksumOK(data[:ataSectorSize]) {
		return nil, errATAChecksum
	}
	thresh := map[int]int{}
	if len(thresholds) >= ataSectorSize && checksumOK(thresholds[:ataSectorSize]) {
		for i := range ataAttrEntries {
			e := thresholds[ataAttrOffset+i*ataAttrSize:]
			if e[0] != 0 {
				thresh[int(e[0])] = int(e[1])
			}
		}
	}
	var out []Attribute
	for i := range ataAttrEntries {
		e := data[ataAttrOffset+i*ataAttrSize:]
		if e[0] == 0 {
			continue
		}
		var raw [8]byte
		copy(raw[:6], e[5:11])
		a := Attribute{
			ID:     int(e[0]),
			Name:   AttributeName(int(e[0])),
			Value:  int(e[3]),
			Worst:  int(e[4]),
			Thresh: thresh[int(e[0])],
			Raw:    int64(binary.LittleEndian.Uint64(raw[:])),
		}
		a.Failing = a.Thresh > 0 && a.Value <= a.Thresh
		out = append(out, a)
	}
	return out, nil
}

// checksumOK checks a SMART data sector's checksum: all 512 bytes add up
// to 0. A sector whose checksum byte (511) and revision (bytes 0-1) are
// both zero is from a device that does not fill the checksum in, and
// passes too.
func checksumOK(b []byte) bool {
	if len(b) < ataSectorSize {
		return false
	}
	var sum byte
	for _, c := range b[:ataSectorSize] {
		sum += c
	}
	return sum == 0 || (b[511] == 0 && b[0] == 0 && b[1] == 0)
}

// ATAIdentify is what IDENTIFY DEVICE tells.
type ATAIdentify struct {
	Serial   string
	Firmware string
	Model    string
	// Sectors is the LBA48 (else LBA28) capacity in logical sectors.
	Sectors uint64
	// SectorSize is the logical sector size in bytes.
	SectorSize int
	// Rotation is the nominal media rotation rate: 1 for non-rotating
	// (SSD), an RPM, or 0 when not reported.
	Rotation int
}

// ParseATAIdentify decodes the 512-byte IDENTIFY DEVICE data. Its strings
// are stored with the two bytes of each word swapped.
func ParseATAIdentify(b []byte) (ATAIdentify, error) {
	if len(b) < ataSectorSize {
		return ATAIdentify{}, errShortATA
	}
	w := func(i int) uint16 { return binary.LittleEndian.Uint16(b[2*i:]) }
	id := ATAIdentify{
		Serial:     ataString(b[20:40]),
		Firmware:   ataString(b[46:54]),
		Model:      ataString(b[54:94]),
		SectorSize: 512,
		Rotation:   int(w(217)),
	}
	if w(83)&(1<<10) != 0 { // 48-bit addressing
		id.Sectors = uint64(w(100)) | uint64(w(101))<<16 | uint64(w(102))<<32 | uint64(w(103))<<48
	} else {
		id.Sectors = uint64(w(60)) | uint64(w(61))<<16
	}
	// Word 106: bit 14 set, bit 15 clear means valid; bit 12: logical
	// sector longer than 256 words, size in words 117-118.
	if v := w(106); v&0xC000 == 0x4000 && v&(1<<12) != 0 {
		if words := uint32(w(117)) | uint32(w(118))<<16; words > 0 {
			id.SectorSize = int(words) * 2
		}
	}
	return id, nil
}

func ataString(b []byte) string {
	s := make([]byte, len(b))
	for i := 0; i+1 < len(b); i += 2 {
		s[i], s[i+1] = b[i+1], b[i]
	}
	return cleanString(string(s))
}

// ATA Device Statistics log (General Purpose Log 04h, ACS-3): pages of 512
// bytes, each statistic a little-endian QWORD whose bit 63 says it is
// supported and bit 62 that the value is valid; the value is in the low 48
// bits (a signed byte for temperatures).
const (
	ataLogDeviceStats   = 0x04
	devStatGeneral      = 1
	devStatErrors       = 4
	devStatTemperature  = 5
	devStatTransport    = 6
	devStatSolidState   = 7
	devStatSupported    = 1 << 63
	devStatValid        = 1 << 62
	devStatValueMask    = 1<<48 - 1
	devStatPageNumberAt = 2
)

// devStat returns the statistic at offset of a Device Statistics page.
func devStat(page []byte, offset int) (int64, bool) {
	if len(page) < offset+8 {
		return 0, false
	}
	q := binary.LittleEndian.Uint64(page[offset:])
	if q&devStatSupported == 0 || q&devStatValid == 0 {
		return 0, false
	}
	return int64(q & devStatValueMask), true
}

// ApplyDeviceStatsPage fills h from one page of the Device Statistics log;
// it reports whether the page was one it knows and had valid data.
func ApplyDeviceStatsPage(h *Health, page []byte, sectorSize int) bool {
	if len(page) < ataSectorSize {
		return false
	}
	if sectorSize <= 0 {
		sectorSize = 512
	}
	got := false
	set := func(dst **int64, offset int, mul int64) {
		if v, ok := devStat(page, offset); ok {
			*dst = new(v * mul)
			got = true
		}
	}
	switch int(page[devStatPageNumberAt]) {
	case devStatGeneral:
		set(&h.PowerCycles, 8, 1)
		set(&h.PowerOnHours, 16, 1)
		set(&h.DataWritten, 24, int64(sectorSize))
		set(&h.DataRead, 40, int64(sectorSize))
	case devStatErrors:
		// "Number of Reported Uncorrectable Errors": attribute 187's
		// counterpart, not 198's.
		set(&h.ReportedUncorrectable, 8, 1)
	case devStatTemperature:
		if v, ok := devStat(page, 8); ok {
			h.Temperature = new(int(int8(v & 0xFF)))
			got = true
		}
	case devStatTransport:
		set(&h.CRCErrors, 24, 1)
	case devStatSolidState:
		if v, ok := devStat(page, 8); ok {
			h.PercentUsed = new(int(v & 0xFF))
			h.WearSource = "ata:device-statistics"
			got = true
		}
	}
	return got
}

// applyATA fills h's summary fields from an attribute table. Only IDs
// whose meaning nearly every vendor shares are used; wear comes from the
// vendor attributes that report remaining life as their normalized value.
//
// native says the table is the native reader's, whose attribute names are
// the generic defaults: "Total_LBAs_Written" is then a guess, and vendors
// count 241/242 in 512-byte sectors, 32 MiB (Intel) or GiB (SandForce,
// Kingston, many others). Those are used only for vendors known to count
// sectors; smartctl's names come from its drive database and carry the unit.
func applyATA(h *Health, attrs []Attribute, ssd, native bool) {
	h.Protocol = ProtocolATA
	h.Attributes = attrs
	byID := map[int]Attribute{}
	for _, a := range attrs {
		byID[a.ID] = a
	}
	// Counters: the low 32 bits of the raw value (vendors put other
	// things in the upper bytes).
	for _, c := range []struct {
		dst **int64
		id  int
	}{
		{&h.Reallocated, 5},
		{&h.Pending, 197},
		{&h.Uncorrectable, 198},
		{&h.ReportedUncorrectable, 187},
		{&h.CRCErrors, 199},
		{&h.PowerOnHours, 9},
		{&h.PowerCycles, 12},
	} {
		if a, ok := byID[c.id]; ok && *c.dst == nil {
			*c.dst = new(a.Raw & low32)
		}
	}
	if h.UnsafeShutdowns == nil {
		h.UnsafeShutdowns = unsafeShutdowns(byID, h.Model, ssd)
	}
	if h.Temperature == nil {
		h.Temperature = ataTemperature(byID)
	}
	if !native || lbaVendor(h.Model) {
		fromAttrs := false
		if h.DataWritten == nil {
			h.DataWritten = ataBytes(byID, 241)
			fromAttrs = h.DataWritten != nil
		}
		if h.DataRead == nil {
			h.DataRead = ataBytes(byID, 242)
			fromAttrs = fromAttrs || h.DataRead != nil
		}
		h.dataFromAttrs = native && fromAttrs
	}
	if ssd && h.PercentUsed == nil {
		if a, src, ok := wearAttribute(byID, h.Model); ok {
			h.PercentUsed = new(100 - a.Value)
			h.WearSource = src
		}
	}
	if slices.ContainsFunc(attrs, func(a Attribute) bool { return a.Failing && prefailure(a.ID) }) {
		h.SmartPassed = new(false)
	}
}

const low32 = 1<<32 - 1

// unsafeShutdowns finds the vendor's count of power losses: Micron's 174,
// a hard disk's emergency retracts (192), Samsung's 235.
func unsafeShutdowns(byID map[int]Attribute, model string, ssd bool) *int64 {
	for _, id := range []int{174, 192, 235} {
		a, ok := byID[id]
		if !ok || (id == 235 && !isSamsung(model)) || (id == 192 && ssd && !nameHas(a, "Unsafe", "Unexpect")) {
			continue
		}
		return new(a.Raw & low32)
	}
	return nil
}

// ataTemperature reads the temperature from the low byte of 194 or 190.
func ataTemperature(byID map[int]Attribute) *int {
	for _, id := range []int{194, 190} {
		if a, ok := byID[id]; ok && a.Raw&0xFF > 0 && a.Raw&0xFF < 150 {
			return new(int(a.Raw & 0xFF))
		}
	}
	return nil
}

// ataBytes converts a Total_*_Written/Read attribute to bytes, nil when
// its unit is not known.
func ataBytes(byID map[int]Attribute, id int) *int64 {
	a, ok := byID[id]
	if !ok {
		return nil
	}
	if mul := writeUnit(a.Name); mul > 0 {
		return new(a.Raw & (1<<48 - 1) * mul)
	}
	return nil
}

// isSSDATA guesses whether an ATA drive is an SSD from what was read.
func isSSDATA(attrs []Attribute) bool {
	for _, a := range attrs {
		switch a.ID {
		case 3, 4, 10, 191, 193: // spin-up, start/stop, spin retry, g-sense, load cycles
			return false
		}
	}
	return true
}

// wearAttribute finds a vendor attribute whose normalized value is the
// remaining life in percent.
func wearAttribute(byID map[int]Attribute, model string) (Attribute, string, bool) {
	type cand struct {
		id   int
		when func() bool
	}
	cands := []cand{
		{233, func() bool { return isIntel(model) || nameHas(byID[233], "Wearout", "Life") }},
		{231, func() bool { return nameHas(byID[231], "Life") }}, // a temperature on some disks
		{202, func() bool { return isMicron(model) || nameHas(byID[202], "Lifetime", "Life") }},
		{177, func() bool { return isSamsung(model) }},
		{169, func() bool { return nameHas(byID[169], "Lifetime", "Life") }},
	}
	for _, c := range cands {
		a, ok := byID[c.id]
		if !ok || a.Value < 1 || a.Value > 100 || !c.when() {
			continue
		}
		return a, "ata:" + strconv.Itoa(c.id), true
	}
	return Attribute{}, "", false
}

// writeUnit returns the bytes per raw unit of a Total_*_Written/Read
// attribute from its name (smartctl's drive database names the unit),
// 0 when unknown.
func writeUnit(name string) int64 {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "32mib"):
		return 32 << 20
	case strings.Contains(n, "gib"), strings.Contains(n, "_gb"):
		return 1 << 30
	case strings.Contains(n, "mib"):
		return 1 << 20
	case strings.Contains(n, "lba"), strings.Contains(n, "sector"):
		return 512
	}
	return 0
}

// prefailure lists attributes whose failing threshold predicts failure
// (the pre-fail flag is the device's to set; these are the classic ones).
func prefailure(id int) bool {
	switch id {
	case 1, 3, 5, 7, 10, 11, 196, 197, 198, 201, 230, 231, 232, 233:
		return true
	}
	return false
}

func nameHas(a Attribute, parts ...string) bool {
	for _, p := range parts {
		if strings.Contains(strings.ToLower(a.Name), strings.ToLower(p)) {
			return true
		}
	}
	return false
}

// lbaVendor reports whether a drive's maker counts attributes 241/242 in
// 512-byte sectors (smartctl's drive database: Samsung, Crucial / Micron,
// Seagate's hard disks and WD's hard disks). Others use larger units.
func lbaVendor(model string) bool {
	m := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(model)), "ata ") // Windows' vendor placeholder
	switch {
	case isSamsung(model), isMicron(model):
		return true
	case strings.HasPrefix(m, "st") && len(m) > 2 && m[2] >= '0' && m[2] <= '9':
		return true // Seagate: ST2000DM008
	case strings.HasPrefix(m, "wdc wd") && !strings.HasPrefix(m, "wdc wds"):
		return true // WD hard disks, not their SSDs (WDS..., in GiB)
	}
	return false
}

func isSamsung(model string) bool { return strings.Contains(strings.ToLower(model), "samsung") }
func isIntel(model string) bool   { return strings.Contains(strings.ToLower(model), "intel") }
func isMicron(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "micron") || strings.Contains(m, "crucial") || strings.HasPrefix(m, "ct")
}
