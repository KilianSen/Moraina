package health

import (
	"encoding/binary"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// fixChecksum sets byte 511 so that the sector's bytes add up to 0.
func fixChecksum(b []byte) {
	var sum byte
	for _, c := range b[:511] {
		sum += c
	}
	b[511] = -sum
}

// ataSMARTData builds SMART READ DATA with the self-test fields (ACS-3
// Table 133) and a power-on hours attribute.
func ataSMARTData(status, caps, short, ext byte, extWord uint16, poh uint32) []byte {
	b := make([]byte, 512)
	b[0] = 0x10 // revision
	// Attribute 9 in the first entry: id, flags, value, worst, raw.
	b[2] = 9
	b[5], b[6] = 100, 100
	binary.LittleEndian.PutUint32(b[7:], poh)
	b[363] = status
	b[367] = caps
	b[372] = short
	b[373] = ext
	binary.LittleEndian.PutUint16(b[375:], extWord)
	fixChecksum(b)
	return b
}

func TestParseATASelfTestData(t *testing.T) {
	b := ataSMARTData(0xF4, 0x5B, 2, 0xFF, 615, 12345)
	info, err := parseATASelfTestData(b)
	if err != nil {
		t.Fatal(err)
	}
	if !info.supported || info.status != 0xF4 || info.shortMinutes != 2 || info.extendedMinutes != 615 {
		t.Fatalf("info = %+v", info)
	}
	var st SelfTestStatus
	if err := applyATASelfTestData(&st, b); err != nil {
		t.Fatal(err)
	}
	if !st.Running || st.Progress != 60 || !st.Known || st.PowerOnHours == nil || *st.PowerOnHours != 12345 {
		t.Fatalf("status = %+v", st)
	}
	// A byte-sized extended time is used as it is.
	if info, _ := parseATASelfTestData(ataSMARTData(0, 0x5B, 1, 90, 615, 0)); info.extendedMinutes != 90 {
		t.Fatalf("extended = %d", info.extendedMinutes)
	}
	// Bit 4 clear: no self-tests.
	if info, _ := parseATASelfTestData(ataSMARTData(0, 0x01, 0, 0, 0, 0)); info.supported {
		t.Fatal("supported without bit 4")
	}
	if _, err := parseATASelfTestData(b[:511]); err == nil {
		t.Fatal("short data accepted")
	}
	bad := slices.Clone(b)
	bad[511]++
	if _, err := parseATASelfTestData(bad); err == nil {
		t.Fatal("bad checksum accepted")
	}
}

func TestATAExecStatus(t *testing.T) {
	for _, c := range []struct {
		v         byte
		result    SelfTestResult
		remaining int
	}{
		{0x00, ResultPassed, 0},
		{0x10, ResultAborted, 0},
		{0x20, ResultInterrupted, 0},
		{0x30, ResultFailed, 0},
		{0x49, ResultFailed, 0},
		{0x50, ResultFailed, 0},
		{0x60, ResultFailed, 0},
		{0x79, ResultFailed, 0},
		{0x80, ResultFailed, 0},
		{0x90, ResultUnknown, 0},
		{0xF9, ResultRunning, 90},
		{0xF0, ResultRunning, 0},
		{0xFF, ResultRunning, 100}, // 15 tens: clamped
	} {
		r, text, rem := ataExecStatus(c.v)
		if r != c.result || rem != c.remaining || text == "" {
			t.Errorf("ataExecStatus(%#x) = %s %q %d", c.v, r, text, rem)
		}
	}
}

// ataLogEntry writes self-test log descriptor i (0-based).
func ataLogEntry(b []byte, i int, test, status byte, hours uint16, lba uint32) {
	e := b[2+i*24:]
	e[0], e[1] = test, status
	binary.LittleEndian.PutUint16(e[2:], hours)
	binary.LittleEndian.PutUint32(e[5:], lba)
}

func TestParseATASelfTestLog(t *testing.T) {
	b := make([]byte, 512)
	b[0] = 1
	ataLogEntry(b, 0, 0x02, 0x00, 100, 0)
	ataLogEntry(b, 1, 0x01, 0x79, 150, 0x00ABCDEF)
	ataLogEntry(b, 2, 0x01, 0xF3, 160, 0)
	b[508] = 3 // the most recent is descriptor 3 (1-based)
	fixChecksum(b)
	es, err := parseATASelfTestLog(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 3 {
		t.Fatalf("%d entries", len(es))
	}
	if es[0].Kind != SelfTestShort || es[0].Result != ResultRunning || es[0].Remaining != 30 || *es[0].PowerOnHours != 160 {
		t.Errorf("entry 0 = %+v", es[0])
	}
	if es[1].Result != ResultFailed || es[1].FailingLBA == nil || *es[1].FailingLBA != 0x00ABCDEF {
		t.Errorf("entry 1 = %+v", es[1])
	}
	if es[2].Kind != SelfTestExtended || es[2].Result != ResultPassed || es[2].FailingLBA != nil {
		t.Errorf("entry 2 = %+v", es[2])
	}
}

func TestParseATASelfTestLogWraps(t *testing.T) {
	// 21 descriptors written in a ring; the most recent is the second.
	b := make([]byte, 512)
	b[0] = 1
	for i := range 21 {
		ataLogEntry(b, i, 0x01, 0x00, uint16(1000+i), 0)
	}
	ataLogEntry(b, 0, 0x01, 0x00, 2000, 0)
	ataLogEntry(b, 1, 0x02, 0x00, 2001, 0)
	b[508] = 2
	fixChecksum(b)
	es, err := parseATASelfTestLog(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 21 || *es[0].PowerOnHours != 2001 || *es[1].PowerOnHours != 2000 || *es[2].PowerOnHours != 1020 || *es[20].PowerOnHours != 1002 {
		t.Fatalf("order: %v %v %v %v", *es[0].PowerOnHours, *es[1].PowerOnHours, *es[2].PowerOnHours, *es[20].PowerOnHours)
	}
}

func TestParseATASelfTestLogNoIndex(t *testing.T) {
	b := make([]byte, 512)
	b[0] = 1
	ataLogEntry(b, 0, 0x01, 0x00, 5, 0)
	ataLogEntry(b, 1, 0x01, 0x00, 50, 0)
	b[508] = 99 // out of range: ignored
	fixChecksum(b)
	es, err := parseATASelfTestLog(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 || *es[0].PowerOnHours != 50 {
		t.Fatalf("es = %+v", es)
	}
	// "No LBA" values are not shown as a sector.
	ataLogEntry(b, 0, 0x01, 0x70, 5, 0xFFFFFFFF)
	ataLogEntry(b, 1, 0x01, 0x70, 6, 0x0FFFFFFF)
	fixChecksum(b)
	es, _ = parseATASelfTestLog(b)
	for _, e := range es {
		if e.FailingLBA != nil {
			t.Errorf("LBA %d from a no-LBA value", *e.FailingLBA)
		}
	}
	if _, err := parseATASelfTestLog(b[:100]); err == nil {
		t.Fatal("short log accepted")
	}
}

// nvmeSelfTestLogBytes builds a Device Self-test log page (NVMe 2.0
// Figure 211).
func nvmeSelfTestLogBytes(op, done byte) []byte {
	b := make([]byte, nvmeSelfTestLogSize)
	b[0], b[1] = op, done
	for i := range 20 {
		b[4+i*28] = 0x0F // not used
	}
	return b
}

func nvmeEntry(b []byte, i int, code, result, segment, valid byte, poh, lba uint64) {
	e := b[4+i*28:]
	e[0] = code<<4 | result
	e[1] = segment
	e[2] = valid
	binary.LittleEndian.PutUint64(e[4:], poh)
	binary.LittleEndian.PutUint64(e[16:], lba)
}

func TestParseNVMeSelfTestLog(t *testing.T) {
	b := nvmeSelfTestLogBytes(0x2, 40)
	nvmeEntry(b, 0, 1, 0, 0, 0, 1100, 0)
	nvmeEntry(b, 1, 2, 7, 3, 0x02, 900, 5000)
	nvmeEntry(b, 2, 1, 1, 0, 0, 800, 0)
	nvmeEntry(b, 3, 2, 6, 0, 0x00, 700, 77) // LBA not valid
	l, err := parseNVMeSelfTestLog(b)
	if err != nil {
		t.Fatal(err)
	}
	if !l.running || l.kind != SelfTestExtended || l.progress != 40 || len(l.entries) != 4 {
		t.Fatalf("log = %+v", l)
	}
	e := l.entries
	if e[0].Result != ResultPassed || e[0].Kind != SelfTestShort || *e[0].PowerOnHours != 1100 {
		t.Errorf("entry 0 = %+v", e[0])
	}
	if e[1].Result != ResultFailed || e[1].Segment != 3 || e[1].FailingLBA == nil || *e[1].FailingLBA != 5000 {
		t.Errorf("entry 1 = %+v", e[1])
	}
	if e[2].Result != ResultAborted {
		t.Errorf("entry 2 = %+v", e[2])
	}
	if e[3].FailingLBA != nil || e[3].Segment != 0 {
		t.Errorf("entry 3 = %+v", e[3])
	}
	idle, _ := parseNVMeSelfTestLog(nvmeSelfTestLogBytes(0, 99))
	if idle.running || idle.progress != -1 || len(idle.entries) != 0 {
		t.Errorf("idle = %+v", idle)
	}
	// The completion is 7 bits.
	if l, _ := parseNVMeSelfTestLog(nvmeSelfTestLogBytes(1, 0xFF)); l.progress != 100 {
		t.Errorf("progress = %d", l.progress)
	}
	if _, err := parseNVMeSelfTestLog(b[:nvmeSelfTestLogSize-1]); err == nil {
		t.Fatal("short log accepted")
	}
}

func TestNVMeSelfTestCaps(t *testing.T) {
	id := make([]byte, 4096)
	binary.LittleEndian.PutUint16(id[256:], 0x0017) // Security, Format, Firmware, Self-test
	binary.LittleEndian.PutUint16(id[316:], 95)
	ok, ext, err := nvmeSelfTestCaps(id)
	if err != nil || !ok || ext != 95 {
		t.Fatalf("caps = %v %d %v", ok, ext, err)
	}
	binary.LittleEndian.PutUint16(id[256:], 0x0007)
	if ok, _, _ := nvmeSelfTestCaps(id); ok {
		t.Fatal("supported without OACS bit 4")
	}
	if _, _, err := nvmeSelfTestCaps(id[:317]); err == nil {
		t.Fatal("short identify accepted")
	}
}

// Command construction, checked against the specifications' values.
func TestSelfTestCommands(t *testing.T) {
	for kind, want := range map[SelfTestKind][5]byte{
		SelfTestShort:    {0xD4, 0, 0x01, 0x4F, 0xC2},
		SelfTestExtended: {0xD4, 0, 0x02, 0x4F, 0xC2},
		SelfTestAbort:    {0xD4, 0, 0x7F, 0x4F, 0xC2},
	} {
		got, err := ataSelfTestRegisters(kind)
		if err != nil || got != want {
			t.Errorf("ataSelfTestRegisters(%s) = % x, %v", kind, got, err)
		}
		// Never a captive mode (bit 7 of the subcommand).
		if got[2]&0x80 != 0 {
			t.Errorf("%s is captive", kind)
		}
	}
	for _, k := range []SelfTestKind{SelfTestConveyance, SelfTestSelective, SelfTestOffline, "", "captive"} {
		if _, err := ataSelfTestRegisters(k); err == nil {
			t.Errorf("ataSelfTestRegisters(%q) accepted", k)
		}
		if _, err := nvmeSelfTestCDW10(k); err == nil {
			t.Errorf("nvmeSelfTestCDW10(%q) accepted", k)
		}
	}
	if got := ataReadLogRegisters(0x06); got != [5]byte{0xD5, 1, 0x06, 0x4F, 0xC2} {
		t.Errorf("read log = % x", got)
	}
	for kind, want := range map[SelfTestKind]uint32{SelfTestShort: 1, SelfTestExtended: 2, SelfTestAbort: 0xF} {
		if got, err := nvmeSelfTestCDW10(kind); err != nil || got != want {
			t.Errorf("nvmeSelfTestCDW10(%s) = %#x, %v", kind, got, err)
		}
	}
	if nvmeAdminDeviceSelfTest != 0x14 || nvmeNSIDAll != 0xFFFFFFFF {
		t.Error("Device Self-test opcode or namespace")
	}
	// 564 bytes = 141 dwords: NUMDL 140 (0x8C), log 06h.
	if nvmeSelfTestLogCDW10 != 0x008C0006 || nvmeSelfTestLogSize != 564 {
		t.Errorf("log CDW10 = %#x, size %d", nvmeSelfTestLogCDW10, nvmeSelfTestLogSize)
	}
}

func TestSatCDB(t *testing.T) {
	for _, c := range []struct {
		name   string
		cdb    [16]byte
		expect [16]byte
	}{
		{
			"SMART READ DATA",
			satCDB(0xB0, [5]byte{0xD0, 1, 1, 0x4F, 0xC2}, true, false),
			[16]byte{0x85, 0x08, 0x0E, 0, 0xD0, 0, 0x01, 0, 0x01, 0, 0x4F, 0, 0xC2, 0, 0xB0, 0},
		},
		{
			"SMART READ LOG 06h",
			satCDB(0xB0, ataReadLogRegisters(6), true, false),
			[16]byte{0x85, 0x08, 0x0E, 0, 0xD5, 0, 0x01, 0, 0x06, 0, 0x4F, 0, 0xC2, 0, 0xB0, 0},
		},
		{
			"EXECUTE OFF-LINE IMMEDIATE short",
			satCDB(0xB0, [5]byte{0xD4, 0, 1, 0x4F, 0xC2}, false, false),
			[16]byte{0x85, 0x06, 0x00, 0, 0xD4, 0, 0, 0, 0x01, 0, 0x4F, 0, 0xC2, 0, 0xB0, 0},
		},
		{
			"CHECK POWER MODE",
			satCDB(0xE5, [5]byte{0, 0x5A}, false, true),
			[16]byte{0x85, 0x06, 0x20, 0, 0, 0, 0x5A, 0, 0, 0, 0, 0, 0, 0, 0xE5, 0},
		},
	} {
		if c.cdb != c.expect {
			t.Errorf("%s: % x, want % x", c.name, c.cdb, c.expect)
		}
	}
}

func TestSatRegisters(t *testing.T) {
	// Descriptor format with an ATA Status Return descriptor.
	d := make([]byte, 32)
	d[0], d[7] = 0x72, 14
	copy(d[8:], []byte{0x09, 0x0C, 0, 0, 0, 0xFF, 0, 0, 0, 0, 0, 0, 0xA0, 0x50})
	if count, status, ok := selfTestRegisters(d); !ok || count != 0xFF || status != 0x50 {
		t.Errorf("descriptor: %#x %#x %v", count, status, ok)
	}
	// Fixed format: RECOVERED ERROR, ATA PASS-THROUGH INFORMATION
	// AVAILABLE (00h/1Dh).
	f := make([]byte, 18)
	f[0], f[2], f[7], f[12], f[13] = 0x70, senseRecovered, 10, ascATAInfo, ascqATAInfo
	f[4], f[6] = 0x51, 0x00
	if count, status, ok := selfTestRegisters(f); !ok || count != 0 || status != 0x51 {
		t.Errorf("fixed: %#x %#x %v", count, status, ok)
	}
	// Fixed-format sense of another kind (ILLEGAL REQUEST, or no ASC) holds
	// no registers: its information bytes are not read as them.
	for _, key := range []byte{0, senseIllegalRequest, senseAbortedCommand} {
		g := slices.Clone(f)
		g[2], g[12], g[13] = key, 0x24, 0
		if _, _, ok := selfTestRegisters(g); ok {
			t.Errorf("sense key %#x read as registers", key)
		}
	}
	// A descriptor length beyond the buffer is not read past it.
	d2 := slices.Clone(d[:12])
	d2[7] = 200
	if _, _, ok := selfTestRegisters(d2); ok {
		t.Error("truncated descriptor read")
	}
	for _, b := range [][]byte{nil, {0x72}, make([]byte, 8)} {
		if _, _, ok := selfTestRegisters(b); ok {
			t.Errorf("selfTestRegisters(% x) ok", b)
		}
	}
}

// CHECK POWER MODE's answer counts only with DRDY set and not the seed.
func TestPowerModeOfSense(t *testing.T) {
	for _, c := range []struct {
		r    ataRegs
		ok   bool
		mode byte
	}{
		{ataRegs{Count: 0xFF, Status: 0x50}, true, 0xFF},
		{ataRegs{Count: 0x00, Status: 0x50}, true, 0x00},
		{ataRegs{Count: 0x00, Status: 0x00}, false, 0},          // no DRDY: zeros from the bridge
		{ataRegs{Count: 0x00, Status: 0xD0}, false, 0},          // BSY
		{ataRegs{Count: powerModeSeed, Status: 0x50}, false, 0}, // the input echoed
	} {
		mode, ok := powerModeOfSense(descSense(c.r))
		if ok != c.ok || mode != c.mode {
			t.Errorf("%+v: %#x %v", c.r, mode, ok)
		}
	}
	if _, ok := powerModeOfSense(make([]byte, 32)); ok {
		t.Error("empty sense read as a power mode")
	}
}

// A self-test query reads the drive only if its power mode is known to be
// active, or it cannot spin up (or is known to be awake).
func TestSelfTestPowerGate(t *testing.T) {
	never := func() bool { t.Error("asked whether it may wake although the mode is known"); return false }
	if asleep, proceed := selfTestPowerGate(0x00, true, never); !asleep || proceed {
		t.Errorf("standby: %v %v", asleep, proceed)
	}
	if asleep, proceed := selfTestPowerGate(0xFF, true, never); asleep || !proceed {
		t.Errorf("active: %v %v", asleep, proceed)
	}
	if asleep, proceed := selfTestPowerGate(0, false, func() bool { return false }); asleep || proceed {
		t.Errorf("unknown, may rotate: %v %v", asleep, proceed)
	}
	if asleep, proceed := selfTestPowerGate(0, false, func() bool { return true }); asleep || !proceed {
		t.Errorf("unknown, may wake: %v %v", asleep, proceed)
	}
}

// Garbage of every length must not panic any parser.
func TestSelfTestParsersFuzz(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		b := make([]byte, r.IntN(700))
		for i := range b {
			b[i] = byte(r.UintN(256))
		}
		if len(b) >= 512 && r.IntN(2) == 0 {
			fixChecksum(b)
		}
		_, _ = parseATASelfTestData(b)
		_, _ = parseATASelfTestLog(b)
		_, _ = parseNVMeSelfTestLog(b)
		_, _, _ = nvmeSelfTestCaps(b)
		_, _, _ = selfTestRegisters(b)
		var st SelfTestStatus
		_ = applyATASelfTestData(&st, b)
		applyATASelfTestLog(&st, b)
		if es, err := parseATASelfTestLog(b); err == nil {
			for _, e := range es {
				if e.FailingLBA != nil && *e.FailingLBA > ataSelfTestLBAMask {
					t.Fatalf("LBA %d beyond 28 bits", *e.FailingLBA)
				}
			}
		}
		if l, err := parseNVMeSelfTestLog(b); err == nil && (l.progress > 100 || len(l.entries) > 20) {
			t.Fatalf("log = %+v", l)
		}
	}
}

func TestDateLog(t *testing.T) {
	es := []SelfTestEntry{{PowerOnHours: new(int64(990))}, {PowerOnHours: new(int64(1001))}, {}}
	dateLog(es, new(int64(1000)), 100000, false)
	if es[0].At != 100000-10*3600 || es[1].At != 0 || es[2].At != 0 {
		t.Fatalf("dates = %d %d %d", es[0].At, es[1].At, es[2].At)
	}
	// 16-bit hours of a drive older than 65,536 hours.
	w := []SelfTestEntry{{PowerOnHours: new(int64(4466))}}
	dateLog(w, new(int64(70010)), 1000000, true)
	if w[0].At != 1000000-8*3600 {
		t.Fatalf("wrapped date = %d", w[0].At)
	}
	dateLog(w, nil, 5, true) // no age: left alone
}

func TestSmartctlSelfTestArgs(t *testing.T) {
	if got := smartctlStatusArgs("/dev/sda"); !slices.Equal(got, []string{"-j", "-c", "-A", "-l", "selftest", "-n", "standby", "/dev/sda"}) {
		t.Errorf("status args = %v", got)
	}
	for _, c := range []struct {
		kind SelfTestKind
		wake bool
		want []string
	}{
		{SelfTestShort, false, []string{"-j", "-n", "standby", "-t", "short", "/dev/pd0"}},
		{SelfTestExtended, true, []string{"-j", "-t", "long", "/dev/pd0"}},
		{SelfTestAbort, false, []string{"-j", "-n", "standby", "-X", "/dev/pd0"}},
	} {
		got, err := smartctlStartArgs(c.kind, "/dev/pd0", c.wake)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("start args %s = %v, %v", c.kind, got, err)
		}
		if slices.Contains(got, "-C") {
			t.Errorf("%s: captive", c.kind)
		}
	}
	if _, err := smartctlStartArgs("offline", "/dev/pd0", false); err == nil {
		t.Error("offline accepted")
	}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseSmartctlSelfTest(t *testing.T) {
	const now = 2_000_000_000
	st, err := parseSmartctlSelfTest(readFixture(t, "smartctl-selftest-ata-running.json"), 0, now)
	if err != nil {
		t.Fatal(err)
	}
	if st.Protocol != ProtocolATA || !st.Supported || !st.Known || !st.Running || st.Progress != 40 ||
		st.RunningKind != SelfTestExtended || st.ShortMinutes != 2 || st.ExtendedMinutes != 470 || len(st.Log) != 2 {
		t.Fatalf("running = %+v", st)
	}
	if st.Log[1].Result != ResultPassed || st.Log[1].At != now-168*3600 {
		t.Errorf("log[1] = %+v", st.Log[1])
	}

	st, err = parseSmartctlSelfTest(readFixture(t, "smartctl-selftest-ata-failed.json"), 0x80, now)
	if err != nil {
		t.Fatal(err)
	}
	if st.Running || len(st.Log) != 2 {
		t.Fatalf("failed = %+v", st)
	}
	e := st.Log[0]
	if e.Result != ResultFailed || e.FailingLBA == nil || *e.FailingLBA != 123456789 || e.At != now-8*3600 {
		t.Errorf("failed entry = %+v (at %d)", e, e.At)
	}

	st, err = parseSmartctlSelfTest(readFixture(t, "smartctl-selftest-nvme.json"), 0, now)
	if err != nil {
		t.Fatal(err)
	}
	if st.Protocol != ProtocolNVMe || !st.Supported || !st.Running || st.Progress != 40 || st.RunningKind != SelfTestExtended || st.ShortMinutes != 2 {
		t.Fatalf("nvme = %+v", st)
	}
	if len(st.Log) != 2 || st.Log[1].Segment != 3 || *st.Log[1].FailingLBA != 5000 || st.Log[0].At != now-100*3600 {
		t.Errorf("nvme log = %+v", st.Log)
	}

	st, err = parseSmartctlSelfTest(readFixture(t, "smartctl-selftest-standby.json"), 2, now)
	if err == nil || !st.Asleep {
		t.Fatalf("standby = %+v, %v", st, err)
	}
	if _, err := parseSmartctlSelfTest([]byte("not json"), 1, now); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestParseSmartctlStart(t *testing.T) {
	if err := parseSmartctlStart([]byte(`{"smartctl":{"exit_status":0}}`), 0); err != nil {
		t.Errorf("ok start: %v", err)
	}
	if err := parseSmartctlStart([]byte(`{"smartctl":{"exit_status":4,"messages":[{"string":"Command failed"}]}}`), 4); err == nil {
		t.Error("failed command accepted")
	}
	if err := parseSmartctlStart(readFixture(t, "smartctl-selftest-standby.json"), 2); err == nil {
		t.Error("standby accepted")
	}
	if err := parseSmartctlStart(nil, 2); err == nil {
		t.Error("open failure accepted")
	}
}

func TestParseSelfTestKind(t *testing.T) {
	for _, ok := range []string{"short", "extended", "abort"} {
		if _, err := ParseSelfTestKind(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "long", "conveyance", "SHORT", "offline", "captive"} {
		if _, err := ParseSelfTestKind(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
