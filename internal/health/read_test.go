package health

import (
	"context"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"moraina/internal/drive"
)

func TestIsVirtual(t *testing.T) {
	for _, c := range []struct {
		dev  Device
		want bool
	}{
		{Device{Path: "/dev/sdb", Info: drive.Info{Bus: "Virtual"}}, true},
		{Device{Path: "/dev/loop0"}, true},
		{Device{Path: `\\.\PhysicalDrive1`, Info: drive.Info{Model: "Msft Virtual Disk"}}, true},
		{Device{Path: `\\.\PhysicalDrive0`, Info: drive.Info{Bus: "SAS", Model: "Samsung SSD 870 EVO 1TB"}}, false},
		{Device{Path: "/dev/nvme0n1", Info: drive.Info{Bus: "NVMe"}}, false},
	} {
		if got := IsVirtual(c.dev); got != c.want {
			t.Errorf("IsVirtual(%+v) = %v", c.dev, got)
		}
	}
}

func TestReadVirtual(t *testing.T) {
	h := Read(context.Background(), Device{Path: "/dev/loop7", Info: drive.Info{Model: "loop"}}, "/nonexistent/smartctl")
	if !h.Virtual || h.NeedsAdmin || len(h.Notes) != 0 || h.ID == "" || h.Attributes == nil {
		t.Errorf("%+v", h)
	}
}

// A read that does not return is given up on at the deadline, and the
// device is not asked again until it has returned.
func TestReaderAbandonsAndGuards(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	r := &Reader{read: func(_ context.Context, dev Device, _ string) Health {
		calls.Add(1)
		<-release // stuck, whatever the context says
		return Health{Device: dev.Path, Temperature: new(30)}
	}}
	dev := Device{Path: `\\.\PhysicalDrive3`, Info: drive.Info{Model: "Stuck Disk"}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	h := r.Read(ctx, dev, "")
	if time.Since(start) > 5*time.Second || h.HasData() || len(h.Notes) == 0 || h.ID == "" {
		t.Fatalf("stuck read: %+v after %v", h, time.Since(start))
	}
	// Still stuck: skipped at once, the device is not asked again.
	h = r.Read(context.Background(), dev, "")
	if calls.Load() != 1 || h.HasData() || len(h.Notes) == 0 {
		t.Fatalf("busy device asked again: %d calls, %+v", calls.Load(), h)
	}
	// Another device is read meanwhile.
	other := Device{Path: `\\.\PhysicalDrive4`}
	go func() { time.Sleep(20 * time.Millisecond); close(release) }()
	if h := r.Read(context.Background(), other, ""); !h.HasData() {
		t.Errorf("other device: %+v", h)
	}
	// Once the stuck read returned, the device is read again.
	deadline := time.Now().Add(5 * time.Second)
	for {
		h = r.Read(context.Background(), dev, "")
		if h.HasData() || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !h.HasData() {
		t.Errorf("device not read again after the stuck read returned: %+v", h)
	}
}

// A drive found asleep (or not answering) keeps its last figures, marked
// as stale.
func TestCarryOver(t *testing.T) {
	prev := Health{Device: "d0", Model: "Disk", Temperature: new(35), PowerOnHours: new(int64(100)), Notes: []string{"old"}}
	cur := Health{Device: "d0", Model: "Disk", Asleep: true, Notes: []string{ErrAsleep.Error()}}
	got := CarryOver(cur, prev, 1234)
	if !got.Asleep || got.StaleAt != 1234 || got.Temperature == nil || *got.Temperature != 35 ||
		len(got.Notes) != 2 || got.Notes[0] != ErrAsleep.Error() {
		t.Errorf("carried: %+v", got)
	}
	// Carried again, it keeps the time of the reading it came from.
	if again := CarryOver(cur, got, 9999); again.StaleAt != 1234 {
		t.Errorf("stale time moved: %d", again.StaleAt)
	}
	// A fresh reading, or another drive, is not replaced.
	fresh := Health{Model: "Disk", Temperature: new(40)}
	if got := CarryOver(fresh, prev, 1); got.StaleAt != 0 || *got.Temperature != 40 {
		t.Errorf("fresh replaced: %+v", got)
	}
	if got := CarryOver(Health{Model: "Other"}, prev, 1); got.HasData() {
		t.Errorf("another drive's figures carried: %+v", got)
	}
}

func TestMayRotate(t *testing.T) {
	for kind, want := range map[drive.Kind]bool{drive.KindHDD: true, drive.KindUnknown: true, "": true, drive.KindSSD: false} {
		if got := mayRotate(Device{Info: drive.Info{Kind: kind}}); got != want {
			t.Errorf("mayRotate(%q) = %v", kind, got)
		}
	}
}

// A drive the native reader could not learn the power mode of, and that
// nothing else read, is marked not woken, with a note that is true.
func TestNotePowerUnknown(t *testing.T) {
	h := Health{powerUnknown: true}
	notePowerUnknown(&h)
	if !h.NotWoken || len(h.Notes) != 1 || strings.Contains(h.Notes[0], "install") || strings.Contains(h.Notes[0], "USB") || !strings.Contains(h.Notes[0], "in use") {
		t.Errorf("drive: %+v", h)
	}
	// macOS never reports it, bridge or not, so the note blames macOS there.
	want := "USB bridge"
	if runtime.GOOS == "darwin" {
		want = "macOS does not report"
	}
	h = Health{powerUnknown: true, bridge: Bridge{Kind: BridgeUnknown}}
	notePowerUnknown(&h)
	if !h.NotWoken || len(h.Notes) != 1 || !strings.Contains(h.Notes[0], want) {
		t.Errorf("bridge: %+v", h)
	}
}

// smartctl is not run on a disk whose power mode is unknown (its -n
// standby would be ignored) nor on one not woken; it is where the power
// mode is known.
func TestAskSmartctl(t *testing.T) {
	const sc = "/usr/sbin/smartctl"
	for _, c := range []struct {
		name string
		h    Health
		sc   string
		want bool
	}{
		{"awake", Health{Protocol: ProtocolATA}, sc, true},
		{"no smartctl", Health{Protocol: ProtocolATA}, "", false},
		{"power unknown", Health{Protocol: ProtocolATA, powerUnknown: true}, sc, false},
		{"not woken", Health{Protocol: ProtocolATA, NotWoken: true}, sc, false},
		{"asleep (smartctl -n standby agrees)", Health{Protocol: ProtocolATA, Asleep: true}, sc, true},
	} {
		if got := askSmartctl(&c.h, c.sc); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// A disk in a USB enclosure keeps its ID and its last figures when it is
// read awake (its own model and serial through SAT), then asleep (only
// the enclosure's identity), then awake again; an internal drive's ID is
// made the same way.
func TestUSBIdentityStable(t *testing.T) {
	dev := Device{Path: `\\.\PhysicalDrive4`, Info: drive.Info{Bus: "USB"}}
	reading := func(awake bool) Health {
		h := Health{Device: dev.Path, Protocol: ProtocolUnknown, Model: "JMicron Generic", bridge: Bridge{Kind: BridgeSAT}}
		h.osIdentity() // the bridge reports no serial
		if awake {
			if _, err := satRead(&h, newFakeDrive().send, true); err != nil {
				t.Fatal(err)
			}
		} else {
			h.Asleep = true
		}
		finish(&h, dev)
		return h
	}
	a1 := reading(true)
	if a1.Model != "JMicron Generic" || a1.DriveModel != "WDC WD40EFRX-68N32N0" || a1.Name() != "WDC WD40EFRX-68N32N0" || a1.Serial != "WD-WCC7K0000000" || !a1.HasSerial {
		t.Fatalf("awake: %+v", a1)
	}
	s := reading(false)
	if s.ID != a1.ID {
		t.Errorf("asleep ID %s, awake %s", s.ID, a1.ID)
	}
	c := CarryOver(s, a1, 100)
	if !c.HasData() || c.StaleAt != 100 || !c.Asleep || c.ID != a1.ID || c.Name() != a1.DriveModel {
		t.Errorf("carried: %+v", c)
	}
	if a2 := reading(true); a2.ID != a1.ID {
		t.Errorf("awake again: ID %s, was %s", a2.ID, a1.ID)
	}

	// An internal drive: the ID is the OS's model and serial, as before.
	h := Health{Model: "Samsung SSD 870 EVO 1TB", Serial: "S6PX"}
	h.osIdentity()
	finish(&h, Device{Path: `\\.\PhysicalDrive0`})
	if h.ID != DeviceID("Samsung SSD 870 EVO 1TB", "S6PX", `\\.\PhysicalDrive0`) || h.Name() != h.Model {
		t.Errorf("internal: %+v", h)
	}
}

// smartctl's model fills DriveModel only where it differs from the OS's.
func TestMergeDriveModel(t *testing.T) {
	h := Health{Model: "WDC WD40EFRX-68N"}
	merge(&h, Health{Model: "WDC WD40EFRX-68N32N0"})
	if h.Model != "WDC WD40EFRX-68N" || h.DriveModel != "WDC WD40EFRX-68N32N0" {
		t.Errorf("%+v", h)
	}
	h = Health{Model: "Same"}
	merge(&h, Health{Model: "Same"})
	if h.DriveModel != "" {
		t.Errorf("same: %+v", h)
	}
}

func TestParseBlockStat(t *testing.T) {
	at := time.Unix(5, 0)
	c, err := parseBlockStat("  1200 30 9600 400 500 10 4000 300 2 700 700 0 0 0 0\n", at)
	if err != nil || c.reads != 1200 || c.writes != 500 || c.bytesRead != 9600 || c.bytesWrit != 4000 || c.inFlight != 2 || !c.at.Equal(at) {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := parseBlockStat("1 2 3", at); err == nil {
		t.Error("short stat accepted")
	}
	// Requests under way count as use without an earlier sample.
	var a activity
	if !a.awake("sdb", func() (ioCounters, error) { return c, nil }, func(time.Duration) { t.Error("probed") }) {
		t.Error("in-flight I/O not counted as awake")
	}
}
