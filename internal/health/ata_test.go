package health

import (
	"encoding/binary"
	"testing"
)

type attrRow struct {
	id           byte
	value, worst byte
	raw          uint64
	thresh       byte
}

// smartSectors builds SMART READ DATA and READ THRESHOLDS sectors with
// valid checksums.
func smartSectors(rows []attrRow) (data, thresh []byte) {
	data, thresh = make([]byte, 512), make([]byte, 512)
	data[0], thresh[0] = 0x10, 0x10
	for i, r := range rows {
		e := data[2+12*i:]
		e[0], e[3], e[4] = r.id, r.value, r.worst
		var raw [8]byte
		binary.LittleEndian.PutUint64(raw[:], r.raw)
		copy(e[5:11], raw[:6])
		t := thresh[2+12*i:]
		t[0], t[1] = r.id, r.thresh
	}
	for _, b := range [][]byte{data, thresh} {
		var sum byte
		for _, c := range b[:511] {
			sum += c
		}
		b[511] = -sum
	}
	return data, thresh
}

func TestParseATASMART(t *testing.T) {
	data, thresh := smartSectors([]attrRow{
		{id: 5, value: 100, worst: 100, raw: 8, thresh: 10},
		{id: 9, value: 97, worst: 97, raw: 12034},
		{id: 177, value: 92, worst: 92, raw: 80},
		{id: 194, value: 66, worst: 48, raw: 0x0037_0014_0022}, // 34 °C, min 20, max 55
		{id: 197, value: 100, worst: 100, raw: 2},
		{id: 198, value: 100, worst: 100, raw: 1},
		{id: 199, value: 100, worst: 100, raw: 5},
		{id: 241, value: 99, worst: 99, raw: 1_000_000},
	})
	attrs, err := ParseATASMART(data, thresh)
	if err != nil {
		t.Fatal(err)
	}
	if len(attrs) != 8 || attrs[0].Name != "Reallocated_Sector_Ct" || attrs[0].Thresh != 10 || attrs[3].Raw != 0x0037_0014_0022 {
		t.Fatalf("attributes: %+v", attrs)
	}
	h := Health{Model: "Samsung SSD 870 EVO 1TB"}
	applyATA(&h, attrs, true)
	switch {
	case *h.Reallocated != 8, *h.Pending != 2, *h.Uncorrectable != 1, *h.CRCErrors != 5:
		t.Errorf("counters: %d %d %d %d", *h.Reallocated, *h.Pending, *h.Uncorrectable, *h.CRCErrors)
	case *h.Temperature != 34, *h.PowerOnHours != 12034:
		t.Errorf("temperature %d hours %d", *h.Temperature, *h.PowerOnHours)
	case h.PercentUsed == nil || *h.PercentUsed != 8 || h.WearSource != "ata:177":
		t.Errorf("wear %v from %q", h.PercentUsed, h.WearSource)
	case *h.DataWritten != 512_000_000:
		t.Errorf("written %d", *h.DataWritten)
	case h.SmartPassed != nil:
		t.Error("a verdict without a failing attribute")
	}

	// 177 is wear only on Samsung drives.
	h = Health{Model: "Some Other SSD"}
	applyATA(&h, attrs, true)
	if h.PercentUsed != nil {
		t.Errorf("wear from attribute 177 of a non-Samsung drive: %d", *h.PercentUsed)
	}

	data[0]++ // break the checksum
	if _, err := ParseATASMART(data, thresh); err == nil {
		t.Error("bad checksum accepted")
	}
}

func TestATAFailingAttribute(t *testing.T) {
	data, thresh := smartSectors([]attrRow{{id: 5, value: 5, worst: 5, raw: 3000, thresh: 10}})
	attrs, err := ParseATASMART(data, thresh)
	if err != nil {
		t.Fatal(err)
	}
	if !attrs[0].Failing {
		t.Fatal("attribute below threshold not failing")
	}
	var h Health
	applyATA(&h, attrs, false)
	if h.SmartPassed == nil || *h.SmartPassed {
		t.Error("a failing pre-fail attribute did not fail the drive")
	}
}

func TestParseATAIdentify(t *testing.T) {
	b := make([]byte, 512)
	putStr := func(at int, s string, n int) {
		buf := make([]byte, n)
		for i := range buf {
			buf[i] = ' '
		}
		copy(buf, s)
		for i := 0; i < n; i += 2 {
			b[at+i], b[at+i+1] = buf[i+1], buf[i]
		}
	}
	putStr(20, "S6PTNX0T123456", 20)
	putStr(46, "SVT02B6Q", 8)
	putStr(54, "Samsung SSD 870 EVO 1TB", 40)
	binary.LittleEndian.PutUint16(b[83*2:], 1<<10)
	binary.LittleEndian.PutUint64(b[100*2:], 1953525168)
	binary.LittleEndian.PutUint16(b[217*2:], 1)
	id, err := ParseATAIdentify(b)
	if err != nil {
		t.Fatal(err)
	}
	if id.Serial != "S6PTNX0T123456" || id.Firmware != "SVT02B6Q" || id.Model != "Samsung SSD 870 EVO 1TB" ||
		id.Sectors != 1953525168 || id.Rotation != 1 || id.SectorSize != 512 {
		t.Errorf("got %+v", id)
	}
}

func TestDeviceStatistics(t *testing.T) {
	page := func(n byte, entries map[int]uint64) []byte {
		b := make([]byte, 512)
		b[2] = n
		for off, v := range entries {
			binary.LittleEndian.PutUint64(b[off:], devStatSupported|devStatValid|v)
		}
		return b
	}
	var h Health
	if !ApplyDeviceStatsPage(&h, page(devStatGeneral, map[int]uint64{8: 845, 16: 12034, 24: 1000, 40: 2000}), 4096) {
		t.Fatal("general page not applied")
	}
	if *h.PowerCycles != 845 || *h.PowerOnHours != 12034 || *h.DataWritten != 4_096_000 || *h.DataRead != 8_192_000 {
		t.Errorf("general: %+v", h)
	}
	ApplyDeviceStatsPage(&h, page(devStatTemperature, map[int]uint64{8: 0xFE}), 512) // -2 °C
	ApplyDeviceStatsPage(&h, page(devStatSolidState, map[int]uint64{8: 12}), 512)
	if *h.Temperature != -2 || *h.PercentUsed != 12 || h.WearSource != "ata:device-statistics" {
		t.Errorf("temperature %d wear %d", *h.Temperature, *h.PercentUsed)
	}
	// An entry without the valid bit is ignored.
	b := page(devStatTransport, nil)
	binary.LittleEndian.PutUint64(b[24:], devStatSupported|9)
	if ApplyDeviceStatsPage(&h, b, 512) || h.CRCErrors != nil {
		t.Error("invalid statistic used")
	}
}

func TestWriteUnit(t *testing.T) {
	for name, want := range map[string]int64{
		"Total_LBAs_Written": 512, "Host_Writes_32MiB": 32 << 20, "Host_Writes_GiB": 1 << 30,
		"Lifetime_Writes_GiB": 1 << 30, "Host_Writes_MiB": 1 << 20, "Unknown_Attribute": 0,
	} {
		if got := writeUnit(name); got != want {
			t.Errorf("writeUnit(%q) = %d, want %d", name, got, want)
		}
	}
}
