package health

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"moraina/internal/drive"
)

func TestParseIoregStatistics(t *testing.T) {
	b, err := os.ReadFile("testdata/ioreg-blockstorage.plist")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_000_000, 0)
	m, err := parseIoregStatistics(b, at)
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 {
		t.Fatalf("disks: %v", m)
	}
	want := ioCounters{at: at, reads: 11894523, writes: 6630187, bytesRead: 271880458240, bytesWrit: 198723534848}
	if m["disk0"] != want {
		t.Errorf("disk0 = %+v", m["disk0"])
	}
	if c := m["disk4"]; c.reads != 25600 || c.writes != 128 || c.bytesRead != 1048576000 || c.bytesWrit != 524288 {
		t.Errorf("disk4 = %+v", c)
	}
	// A second sample with one more read counts as use.
	var a activity
	if a.seen("disk4", m["disk4"]) {
		t.Error("a first sample counts as use")
	}
	next := m["disk4"]
	next.at, next.reads = at.Add(time.Second), next.reads+1
	if !a.seen("disk4", next) {
		t.Error("a read went unseen")
	}
}

func TestParseIoregStatisticsBad(t *testing.T) {
	for _, in := range []string{"", "not xml", "<plist><array><dict><key>Statistics</key>"} {
		if _, err := parseIoregStatistics([]byte(in), time.Now()); err == nil {
			t.Errorf("%q: no error", in)
		}
	}
	// A single driver printed as a dictionary.
	one := `<plist><dict><key>Statistics</key><dict><key>Operations (Read)</key><integer>7</integer></dict>` +
		`<key>IORegistryEntryChildren</key><array><dict><key>BSD Name</key><string>disk2</string></dict></array></dict></plist>`
	m, err := parseIoregStatistics([]byte(one), time.Now())
	if err != nil || m["disk2"].reads != 7 {
		t.Errorf("single driver: %v %v", m, err)
	}
}

var (
	macHDD = Device{Path: "/dev/disk4", Info: drive.Info{Bus: "USB", Kind: drive.KindHDD, SMARTStatus: "Verified"}}
	macSSD = Device{Path: "/dev/disk0", Info: drive.Info{Bus: "NVMe", Kind: drive.KindSSD, SMARTStatus: "Verified"}}
)

func TestMacPowerGate(t *testing.T) {
	never := func(Device) bool { t.Error("an SSD was probed"); return false }
	h := Health{}
	macPowerGate(&h, macSSD, never)
	if h.powerUnknown || !askSmartctl(&h, "/usr/local/bin/smartctl") {
		t.Errorf("SSD: %+v", h)
	}
	h = Health{}
	macPowerGate(&h, macHDD, func(Device) bool { return true })
	if h.powerUnknown {
		t.Error("a hard disk in use is left alone")
	}
	// Idle: smartctl is not asked; diskutil's verdict stays, explained.
	h = Health{}
	applyMacSMARTStatus(&h, "Verified")
	macPowerGate(&h, macHDD, func(Device) bool { return false })
	if !h.powerUnknown || askSmartctl(&h, "/usr/local/bin/smartctl") || h.SmartPassed == nil || !slices.Contains(h.Methods, "power-state(unknown)") {
		t.Errorf("idle hard disk: %+v", h)
	}
	if len(h.Notes) != 2 {
		t.Errorf("notes: %q", h.Notes)
	}
	// An unknown medium may rotate.
	h = Health{}
	macPowerGate(&h, Device{Path: "/dev/disk5"}, func(Device) bool { return false })
	if !h.powerUnknown {
		t.Error("a disk of unknown kind is handed to smartctl while idle")
	}
}

// On macOS an idle hard disk gets no smartctl status query, and a test is
// started through smartctl only once the user confirmed waking it.
func TestSelfTesterMacPowerUnknown(t *testing.T) {
	awake := false
	var calls [][]string
	tester := &SelfTester{
		elevated: func() bool { return true },
		smartctl: func() string { return "/usr/local/bin/smartctl" },
		native: selfTestOps{status: func(dev Device) (SelfTestStatus, error) {
			return macSelfTestGate(dev, func(Device) bool { return awake })
		}},
		run: func(_ context.Context, _ string, args []string) ([]byte, int, error) {
			calls = append(calls, args)
			return nil, 0, errors.New("fake smartctl")
		},
		goos:    "darwin",
		now:     func() time.Time { return time.Unix(1_000_000, 0) },
		bounded: func(_ context.Context, fn func()) bool { fn(); return true },
	}
	ctx := context.Background()
	st := tester.Status(ctx, macHDD)
	if len(calls) != 0 || !st.PowerUnknown || st.Protocol != ProtocolATA || st.StartVia != "smartctl" || !st.CanStart {
		t.Fatalf("idle: smartctl calls %v, status %+v", calls, st)
	}
	if err := tester.Start(ctx, macHDD, SelfTestShort, false); !errors.Is(err, ErrSelfTestMayBeAsleep) || len(calls) != 0 {
		t.Fatalf("start unconfirmed: %v, calls %v", err, calls)
	}
	if err := tester.Start(ctx, macHDD, SelfTestShort, true); err == nil || len(calls) != 1 || !slices.Contains(calls[0], "-t") {
		t.Fatalf("start confirmed: %v, calls %v", err, calls)
	}
	// In use, or an SSD: smartctl is asked.
	calls = nil
	awake = true
	if st := tester.Status(ctx, macHDD); len(calls) != 1 || st.PowerUnknown {
		t.Errorf("in use: calls %v, status %+v", calls, st)
	}
	calls = nil
	awake = false
	if st := tester.Status(ctx, macSSD); len(calls) != 1 || st.PowerUnknown {
		t.Errorf("SSD: calls %v, status %+v", calls, st)
	}
}

func TestParseIoregStatisticsCaptured(t *testing.T) {
	// Captured on an Apple silicon Mac with ioregArgs: the child IOMedia's
	// BSD name is there only with -l.
	m, err := parseIoregStatistics(fixture(t, "ioreg-blockstorage-apple-ssd.plist"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := m["disk0"]; !ok || c.reads == 0 || c.bytesRead == 0 {
		t.Errorf("disk0: %+v %v (all: %v)", c, ok, m)
	}
}
