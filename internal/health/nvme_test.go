package health

import (
	"encoding/binary"
	"testing"
)

// nvmeLogFixture builds a SMART / Health log page laid out as in the NVMe
// Base Specification (Figure 207).
func nvmeLogFixture() []byte {
	b := make([]byte, nvmeSMARTLogSize)
	b[0] = NVMeWarnSpare | NVMeWarnReliability
	binary.LittleEndian.PutUint16(b[1:], 273+45) // 45 °C
	b[3], b[4], b[5] = 7, 10, 104
	put128 := func(at int, v uint64) { binary.LittleEndian.PutUint64(b[at:], v) }
	put128(32, 1_000)     // data units read
	put128(48, 2_000_000) // data units written
	put128(112, 1520)     // power cycles
	put128(128, 6789)     // power on hours
	put128(144, 87)       // unsafe shutdowns
	put128(160, 3)        // media errors
	put128(176, 2481)     // error log entries
	binary.LittleEndian.PutUint32(b[192:], 12)
	binary.LittleEndian.PutUint16(b[200:], 273+41)
	binary.LittleEndian.PutUint16(b[202:], 273+50)
	return b
}

func TestParseNVMeSMARTLog(t *testing.T) {
	l, err := ParseNVMeSMARTLog(nvmeLogFixture())
	if err != nil {
		t.Fatal(err)
	}
	if l.Temperature != 45 || l.AvailableSpare != 7 || l.SpareThreshold != 10 || l.PercentUsed != 104 {
		t.Errorf("header fields: %+v", l)
	}
	if l.DataUnitsWrite != 2_000_000 || l.PowerOnHours != 6789 || l.UnsafeShutdowns != 87 || l.MediaErrors != 3 || l.ErrorLogEntries != 2481 {
		t.Errorf("counters: %+v", l)
	}
	if len(l.Sensors) != 2 || l.Sensors[1] != 50 || l.WarningTempMin != 12 {
		t.Errorf("sensors %v warning time %d", l.Sensors, l.WarningTempMin)
	}
	var h Health
	applyNVMeLog(&h, l)
	if *h.DataWritten != 2_000_000*512_000 || *h.DataRead != 512_000_000 {
		t.Errorf("bytes written %d read %d", *h.DataWritten, *h.DataRead)
	}
	if h.SmartPassed == nil || *h.SmartPassed || *h.CriticalWarning != 5 || h.Protocol != ProtocolNVMe {
		t.Errorf("verdict: %+v", h)
	}
	if _, err := ParseNVMeSMARTLog(make([]byte, 100)); err == nil {
		t.Error("short log accepted")
	}
}

func TestNVMeCounterSaturates(t *testing.T) {
	b := nvmeLogFixture()
	binary.LittleEndian.PutUint64(b[56:], 1) // high half of data units written
	l, _ := ParseNVMeSMARTLog(b)
	var h Health
	applyNVMeLog(&h, l)
	if *h.DataWritten <= 0 {
		t.Errorf("overflowed to %d", *h.DataWritten)
	}
}

func TestParseNVMeIdentify(t *testing.T) {
	b := make([]byte, nvmeIdentifySize)
	copy(b[4:24], "  S5GXNX0T123456    ")
	copy(b[24:64], "Samsung SSD 980 PRO 1TB                 ")
	copy(b[64:72], "5B2QGXA7")
	binary.LittleEndian.PutUint16(b[266:], 273+82)
	binary.LittleEndian.PutUint16(b[268:], 273+85)
	binary.LittleEndian.PutUint64(b[280:], 1_000_204_886_016)
	id, err := ParseNVMeIdentify(b)
	if err != nil {
		t.Fatal(err)
	}
	want := NVMeIdentify{Serial: "S5GXNX0T123456", Model: "Samsung SSD 980 PRO 1TB", Firmware: "5B2QGXA7", WarningTemp: 82, CriticalTemp: 85, Capacity: 1_000_204_886_016}
	if id != want {
		t.Errorf("got %+v, want %+v", id, want)
	}
	var h Health
	applyNVMeIdentify(&h, id)
	if h.Model != want.Model || *h.TempWarning != 82 || h.Capacity != 1_000_204_886_016 {
		t.Errorf("applied: %+v", h)
	}
}
