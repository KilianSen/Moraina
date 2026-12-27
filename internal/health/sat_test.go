package health

import (
	"bytes"
	"cmp"
	"errors"
	"testing"
)

// The CDBs against the byte layout of ATA PASS-THROUGH in SAT-4 (12.2.2
// and 12.2.3).
func TestSATCDB16(t *testing.T) {
	cases := []struct {
		name string
		c    satCommand
		want [16]byte
	}{
		{"smart read data", satSMARTData, [16]byte{
			0x85, 4 << 1, 0x0E, // PIO data-in; T_DIR, BYTE_BLOCK, T_LENGTH=COUNT
			0, 0xD0, 0, 1, // features, count
			0, 1, 0, 0x4F, 0, 0xC2, // LBA low, mid, high
			0xA0, 0xB0, 0,
		}},
		{"smart thresholds", satSMARTThresh, [16]byte{0x85, 0x08, 0x0E, 0, 0xD1, 0, 1, 0, 1, 0, 0x4F, 0, 0xC2, 0xA0, 0xB0, 0}},
		{"smart status", satSMARTStatus, [16]byte{
			0x85, 3 << 1, 0x20, // the non-data protocol, with CK_COND set
			0, 0xDA, 0, 0, 0, 0, 0, 0x4F, 0, 0xC2, 0xA0, 0xB0, 0,
		}},
		{"identify", satIdentify, [16]byte{0x85, 0x08, 0x0E, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0xA0, 0xEC, 0}},
		{"check power", satCheckPower, [16]byte{0x85, 0x06, 0x20, 0, 0, 0, powerModeSeed, 0, 0, 0, 0, 0, 0, 0xA0, 0xE5, 0}},
	}
	for _, c := range cases {
		got, err := satCDB16(c.c)
		if err != nil || got != c.want {
			t.Errorf("%s: % x, %v; want % x", c.name, got, err, c.want)
		}
	}
}

func TestSATCDB12(t *testing.T) {
	got, err := satCDB12(satSMARTData)
	want := [12]byte{0xA1, 0x08, 0x0E, 0xD0, 1, 1, 0x4F, 0xC2, 0xA0, 0xB0, 0, 0}
	if err != nil || got != want {
		t.Errorf("smart read data: % x, %v", got, err)
	}
	got, _ = satCDB12(satSMARTStatus)
	want = [12]byte{0xA1, 0x06, 0x20, 0xDA, 0, 0, 0x4F, 0xC2, 0xA0, 0xB0, 0, 0}
	if got != want {
		t.Errorf("smart status: % x", got)
	}
}

// Anything but the listed read-only commands is refused, however close.
func TestSATRefusesOtherCommands(t *testing.T) {
	for _, c := range []satCommand{
		{Command: 0xB0, Features: 0xD4, LBAMid: 0x4F, LBAHigh: 0xC2},                                             // SMART EXECUTE OFF-LINE (self-test)
		{Command: 0xB0, Features: 0xD6, Count: 1, LBAMid: 0x4F, LBAHigh: 0xC2, DataIn: true},                     // SMART WRITE LOG
		{Command: 0x35, Count: 1, DataIn: true},                                                                  // WRITE DMA EXT
		{Command: 0xEF, Features: 0x02},                                                                          // SET FEATURES
		{Command: ataCmdIdentify, Count: 1},                                                                      // IDENTIFY without its data phase
		{Command: 0xB0, Features: smartReadData, Count: 1, LBALow: 2, LBAMid: 0x4F, LBAHigh: 0xC2, DataIn: true}, // altered register
	} {
		if _, err := satCDB16(c); !errors.Is(err, errSATForbidden) {
			t.Errorf("%+v: CDB16 not refused", c)
		}
		if _, err := satCDB12(c); !errors.Is(err, errSATForbidden) {
			t.Errorf("%+v: CDB12 not refused", c)
		}
	}
}

// descSense is descriptor-format sense data, RECOVERED ERROR 00h/1Dh, with
// an ATA Status Return descriptor.
func descSense(r ataRegs) []byte {
	return []byte{
		0x72, senseRecovered, ascATAInfo, ascqATAInfo, 0, 0, 0, 14,
		0x09, 0x0C, 0, r.Error, 0, r.Count, 0, r.LBALow, 0, r.LBAMid, 0, r.LBAHigh, r.Device, r.Status,
	}
}

func TestSATRegisters(t *testing.T) {
	want := ataRegs{Count: 0xFF, LBAMid: 0x4F, LBAHigh: 0xC2, Device: 0xA0, Status: 0x50}
	got, err := satRegisters(descSense(want))
	if err != nil || got != want {
		t.Errorf("descriptor: %+v, %v", got, err)
	}
	// Fixed format: INFORMATION is ERROR, STATUS, DEVICE, COUNT; the
	// command-specific information ends with LBA 7:0, 15:8, 23:16.
	fixed := make([]byte, 18)
	fixed[0], fixed[2], fixed[7], fixed[12], fixed[13] = 0x70, senseRecovered, 10, ascATAInfo, ascqATAInfo
	fixed[3], fixed[4], fixed[5], fixed[6] = 0, 0x50, 0xA0, 0xFF
	fixed[9], fixed[10], fixed[11] = 0, 0x2C, 0xF4
	got, err = satRegisters(fixed)
	if err != nil || got.Status != 0x50 || got.Count != 0xFF || got.LBAMid != 0x2C || got.LBAHigh != 0xF4 {
		t.Errorf("fixed: %+v, %v", got, err)
	}
	// Truncated or foreign sense data gives no registers, never a panic.
	for _, b := range [][]byte{nil, {0x72}, {0x72, 1, 0, 0x1D, 0, 0, 0, 40, 0x09, 0x0C, 0}, {0x70, 0, 5}, {0x12, 1, 2}} {
		if _, err := satRegisters(b); err == nil {
			t.Errorf("% x: registers from bad sense data", b)
		}
	}
}

func TestSATCheck(t *testing.T) {
	illegal := []byte{0x72, senseIllegalRequest, ascInvalidOpcode, 0, 0, 0, 0, 0}
	if _, err := satCheck(satIdentify, scsiStatusCheckCondition, illegal); !errors.Is(err, errSATUnsupported) {
		t.Errorf("invalid opcode: %v", err)
	}
	if _, err := satCheck(satIdentify, 0, nil); err != nil {
		t.Errorf("good data-in: %v", err)
	}
	if _, err := satCheck(satSMARTStatus, 0, nil); !errors.Is(err, errSATNoRegisters) {
		t.Errorf("no-data without sense: %v", err)
	}
	// Registers without DRDY (or with BSY) are not the drive's answer.
	for _, st := range []byte{0x00, 0x10, 0xD0} {
		if _, err := satCheck(satCheckPower, scsiStatusCheckCondition, descSense(ataRegs{Count: 0xFF, Status: st})); !errors.Is(err, errSATNoRegisters) {
			t.Errorf("status %#x: %v", st, err)
		}
	}
	if r, err := satCheck(satCheckPower, scsiStatusCheckCondition, descSense(ataRegs{Count: 0xFF, Status: 0x50})); err != nil || r.Count != 0xFF {
		t.Errorf("ready: %+v, %v", r, err)
	}
	rejected := descSense(ataRegs{Error: 0x04, Status: 0x51})
	if _, err := satCheck(satSMARTStatus, scsiStatusCheckCondition, rejected); err == nil {
		t.Error("ERR bit not seen")
	}
}

// fakeSATDrive answers SAT commands like a USB bridge with a drive behind.
type fakeSATDrive struct {
	identify, smart, thresh []byte
	power                   byte // CHECK POWER MODE's answer
	powerStatus             byte // its status register (0 for 50h)
	noPowerRegs             bool // the bridge returns no registers for it
	failing                 bool
	only12                  bool // the bridge knows only ATA PASS-THROUGH (12)
	sent                    [][]byte
}

const scsiStatusCheckCondition = 2

func (d *fakeSATDrive) send(cdb, data []byte) (byte, []byte, error) {
	d.sent = append(d.sent, append([]byte(nil), cdb...))
	if d.only12 && cdb[0] == satOp16 {
		return scsiStatusCheckCondition, []byte{0x70, 0, senseIllegalRequest, 0, 0, 0, 0, 10, 0, 0, 0, 0, ascInvalidOpcode, 0}, nil
	}
	var cmd, feat byte
	if cdb[0] == satOp16 {
		cmd, feat = cdb[14], cdb[4]
	} else {
		cmd, feat = cdb[9], cdb[3]
	}
	switch {
	case cmd == ataCmdCheckPowerMode:
		if d.noPowerRegs {
			return 0, nil, nil
		}
		return scsiStatusCheckCondition, descSense(ataRegs{Count: d.power, Status: cmp.Or(d.powerStatus, 0x50)}), nil
	case cmd == ataCmdIdentify:
		copy(data, d.identify)
	case cmd == ataCmdSMART && feat == smartReadData:
		copy(data, d.smart)
	case cmd == ataCmdSMART && feat == smartReadThresholds:
		copy(data, d.thresh)
	case cmd == ataCmdSMART && feat == smartReturnStatus:
		r := ataRegs{LBAMid: 0x4F, LBAHigh: 0xC2, Status: 0x50}
		if d.failing {
			r.LBAMid, r.LBAHigh = 0xF4, 0x2C
		}
		return scsiStatusCheckCondition, descSense(r), nil
	}
	return 0, nil, nil
}

func identifySector(model, serial string) []byte {
	b := make([]byte, 512)
	put := func(at int, s string, n int) {
		buf := bytes.Repeat([]byte{' '}, n)
		copy(buf, s)
		for i := 0; i < n; i += 2 {
			b[at+i], b[at+i+1] = buf[i+1], buf[i]
		}
	}
	put(20, serial, 20)
	put(46, "FW1", 8)
	put(54, model, 40)
	return b
}

func newFakeDrive() *fakeSATDrive {
	data, thresh := smartSectors([]attrRow{
		{id: 5, value: 100, worst: 100, raw: 0, thresh: 10},
		{id: 9, value: 99, worst: 99, raw: 12345},
		{id: 194, value: 70, worst: 60, raw: 31},
	})
	return &fakeSATDrive{identify: identifySector("WDC WD40EFRX-68N32N0", "WD-WCC7K0000000"), smart: data, thresh: thresh, power: 0xFF}
}

func TestSATRead(t *testing.T) {
	d := newFakeDrive()
	h := Health{Model: "JMicron Generic"}
	asleep, err := satRead(&h, d.send, true)
	if err != nil || asleep {
		t.Fatalf("satRead: %v, asleep %v", err, asleep)
	}
	if h.Model != "JMicron Generic" || h.DriveModel != "WDC WD40EFRX-68N32N0" || h.Serial != "WD-WCC7K0000000" || h.Protocol != ProtocolATA {
		t.Errorf("identity: %q %q %q %v", h.Model, h.DriveModel, h.Serial, h.Protocol)
	}
	if h.PowerOnHours == nil || *h.PowerOnHours != 12345 || h.Temperature == nil || *h.Temperature != 31 {
		t.Errorf("attributes: hours %v temp %v", h.PowerOnHours, h.Temperature)
	}
	if h.SmartPassed == nil || !*h.SmartPassed {
		t.Errorf("verdict: %v", h.SmartPassed)
	}
	for _, cdb := range d.sent {
		if cdb[0] != satOp16 {
			t.Errorf("sent % x", cdb)
		}
	}

	d = newFakeDrive()
	d.failing = true
	h = Health{}
	if _, err := satRead(&h, d.send, true); err != nil || h.SmartPassed == nil || *h.SmartPassed {
		t.Errorf("failing drive: %v, %v", err, h.SmartPassed)
	}
}

// A drive in standby is asked nothing after CHECK POWER MODE.
func TestSATReadAsleep(t *testing.T) {
	d := newFakeDrive()
	d.power = 0x00
	h := Health{}
	asleep, err := satRead(&h, d.send, true)
	if err != nil || !asleep || len(d.sent) != 1 || h.HasData() {
		t.Errorf("asleep %v, err %v, sent %d", asleep, err, len(d.sent))
	}
}

// A drive whose power mode cannot be read (no registers, the seed echoed,
// no DRDY, a failed transfer) is asked nothing more unless it may be woken.
func TestSATReadPowerUnknown(t *testing.T) {
	cases := map[string]func(d *fakeSATDrive) satTransport{
		"no registers": func(d *fakeSATDrive) satTransport { d.noPowerRegs = true; return d.send },
		"echo":         func(d *fakeSATDrive) satTransport { d.power = powerModeSeed; return d.send },
		"no DRDY":      func(d *fakeSATDrive) satTransport { d.power, d.powerStatus = 0x00, 0x01<<4; return d.send },
		"transport": func(d *fakeSATDrive) satTransport {
			return func(cdb, data []byte) (byte, []byte, error) {
				if cdb[14] == ataCmdCheckPowerMode {
					d.sent = append(d.sent, cdb)
					return 0, nil, errors.New("I/O error")
				}
				return d.send(cdb, data)
			}
		},
	}
	for name, mk := range cases {
		d := newFakeDrive()
		send := mk(d)
		h := Health{}
		asleep, err := satRead(&h, send, false)
		if !errors.Is(err, errPowerUnknown) || asleep || len(d.sent) != 1 || h.HasData() {
			t.Errorf("%s: asleep %v, err %v, sent %d", name, asleep, err, len(d.sent))
		}
		d = newFakeDrive()
		send = mk(d)
		h = Health{}
		if asleep, err := satRead(&h, send, true); err != nil || asleep || h.PowerOnHours == nil {
			t.Errorf("%s, may wake: asleep %v, err %v", name, asleep, err)
		}
	}
}

// A bridge that rejects (16) is asked with (12) from then on.
func TestSATReadFallsBackTo12(t *testing.T) {
	d := newFakeDrive()
	d.only12 = true
	h := Health{}
	if _, err := satRead(&h, d.send, true); err != nil || h.PowerOnHours == nil {
		t.Fatalf("satRead: %v", err)
	}
	n16 := 0
	for _, cdb := range d.sent {
		if cdb[0] == satOp16 {
			n16++
		}
	}
	if n16 != 1 {
		t.Errorf("%d ATA PASS-THROUGH (16) sent, want 1", n16)
	}
}

// A bridge that takes no pass-through leaves the reading as it was.
func TestSATReadUnsupported(t *testing.T) {
	refuse := func([]byte, []byte) (byte, []byte, error) {
		return scsiStatusCheckCondition, []byte{0x72, senseIllegalRequest, ascInvalidOpcode, 0, 0, 0, 0, 0}, nil
	}
	h := Health{Model: "ASMT 2115"}
	if _, err := satRead(&h, refuse, true); !errors.Is(err, errSATUnsupported) || h.Model != "ASMT 2115" || h.HasData() {
		t.Errorf("err %v, health %+v", err, h)
	}
	// One answering with zeros (no drive identity) counts as unsupported.
	zeros := func([]byte, []byte) (byte, []byte, error) { return 0, nil, nil }
	h = Health{}
	if _, err := satRead(&h, zeros, true); !errors.Is(err, errSATUnsupported) {
		t.Errorf("zeros: %v", err)
	}
}

func TestBridgeTable(t *testing.T) {
	cases := []struct {
		vid, pid uint16
		kind     BridgeKind
		dtype    string
		sat      bool
	}{
		{0x152d, 0x0583, BridgeJMicronNVMe, "sntjmicron", false},
		{0x0bda, 0x9210, BridgeRealtekNVMe, "sntrealtek", true},
		{0x174c, 0x2362, BridgeASMediaNVMe, "sntasmedia", false},
		{0x174c, 0x55aa, BridgeSAT, "sat", true},
		{0x152d, 0x0578, BridgeSAT, "sat", true},
		{0x1234, 0x5678, BridgeUnknown, "", true},
	}
	for _, c := range cases {
		b := BridgeFor(c.vid, c.pid)
		if b.Kind != c.kind || b.SmartctlType() != c.dtype || b.TriesSAT() != c.sat || !b.IsUSB() {
			t.Errorf("%04x:%04x: %+v", c.vid, c.pid, b)
		}
	}
	if (Bridge{}).IsUSB() || (Bridge{}).TriesSAT() {
		t.Error("no bridge")
	}
	if got := BridgeFor(0x152d, 0x0583).Label(); got != "JMicron JMS583 (152d:0583)" {
		t.Errorf("label %q", got)
	}
}

func TestBridgeFromIDs(t *testing.T) {
	b, ok := bridgeFromInstanceID(`USB\VID_174C&PID_2362\MSFT30012345678`)
	if !ok || b.Kind != BridgeASMediaNVMe {
		t.Errorf("instance ID: %+v %v", b, ok)
	}
	if _, ok := bridgeFromInstanceID(`PCI\VEN_8086&DEV_A0D3&SUBSYS_00000000`); ok {
		t.Error("PCI device taken for a USB bridge")
	}
	b, ok = bridgeFromSysfs("152d\n", "0583\n")
	if !ok || b.Kind != BridgeJMicronNVMe {
		t.Errorf("sysfs: %+v %v", b, ok)
	}
	if _, ok := bridgeFromSysfs("xyz", "0583"); ok {
		t.Error("bad sysfs ID taken")
	}
}

func TestSmartctlArgs(t *testing.T) {
	got := smartctlArgs("/dev/sdb", "sntjmicron")
	want := []string{"-j", "-a", "-n", "standby", "-d", "sntjmicron", "/dev/sdb"}
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%q", got)
		}
	}
	// Only the known types pass.
	if got := smartctlArgs("/dev/sdb", "test"); len(got) != 5 {
		t.Errorf("unknown type passed: %q", got)
	}
}
