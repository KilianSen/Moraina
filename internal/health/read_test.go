package health

import (
	"context"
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
	notePowerUnknown(&h, "")
	if !h.NotWoken || len(h.Notes) != 1 || !strings.Contains(h.Notes[0], "install it") || strings.Contains(h.Notes[0], "USB") {
		t.Errorf("no smartctl: %+v", h)
	}
	h = Health{powerUnknown: true, bridge: Bridge{Kind: BridgeUnknown}}
	notePowerUnknown(&h, "/usr/sbin/smartctl")
	if !h.NotWoken || len(h.Notes) != 1 || strings.Contains(h.Notes[0], "install") || !strings.Contains(h.Notes[0], "USB bridge") {
		t.Errorf("smartctl, bridge: %+v", h)
	}
}
