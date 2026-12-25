package health

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"moraina/internal/drive"
	"moraina/internal/volumes"

	"golang.org/x/sys/windows"
)

func TestParseDiskPerformance(t *testing.T) {
	b := make([]byte, diskPerformanceSize)
	binary.LittleEndian.PutUint64(b[0:], 4096)
	binary.LittleEndian.PutUint64(b[8:], 8192)
	binary.LittleEndian.PutUint32(b[40:], 3)
	binary.LittleEndian.PutUint32(b[44:], 5)
	c, err := parseDiskPerformance(b, time.Unix(1, 0))
	if err != nil || c.bytesRead != 4096 || c.bytesWrit != 8192 || c.reads != 3 || c.writes != 5 {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := parseDiskPerformance(b[:40], time.Now()); err == nil {
		t.Error("short buffer accepted")
	}
}

// A hard disk counts as awake only if its counters moved within the
// window: since a recent sample, or while it is watched now.
func TestActivityAwake(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	at := func(d time.Duration, reads uint32) ioCounters { return ioCounters{at: t0.Add(d), reads: reads} }
	noSleep := func(time.Duration) {}
	seq := func(cs ...ioCounters) func() (ioCounters, error) {
		return func() (ioCounters, error) {
			c := cs[0]
			cs = cs[1:]
			return c, nil
		}
	}
	var a activity
	// First look, no I/O during the probe: not known awake.
	if a.awake(`\\.\PhysicalDrive1`, seq(at(0, 10), at(2*time.Second, 10)), noSleep) {
		t.Error("idle disk counted as awake")
	}
	// A minute later the counters moved: awake, without a probe.
	if !a.awake(`\\.\PHYSICALDRIVE1`, seq(at(time.Minute, 12)), func(time.Duration) { t.Error("probed although the last sample was recent") }) {
		t.Error("disk in use not counted as awake")
	}
	// An hour later they moved again, but that I/O may be an hour old,
	// and the probe sees none: not known awake.
	if a.awake(`\\.\PhysicalDrive1`, seq(at(time.Hour, 20), at(time.Hour+2*time.Second, 20)), noSleep) {
		t.Error("old I/O counted as recent")
	}
	// I/O during the probe: awake.
	if !a.awake(`\\.\PhysicalDrive1`, seq(at(3*time.Hour, 20), at(3*time.Hour+2*time.Second, 21)), noSleep) {
		t.Error("I/O during the probe missed")
	}
	// Counters that cannot be read: not known awake.
	if a.awake(`\\.\PhysicalDrive2`, func() (ioCounters, error) { return ioCounters{}, errors.New("off") }, noSleep) {
		t.Error("unreadable counters counted as awake")
	}
}

func TestMayRotate(t *testing.T) {
	for kind, want := range map[drive.Kind]bool{drive.KindHDD: true, drive.KindUnknown: true, "": true, drive.KindSSD: false} {
		if got := mayRotate(Device{Info: drive.Info{Kind: kind}}); got != want {
			t.Errorf("mayRotate(%q) = %v", kind, got)
		}
	}
}

// TestLiveDiskCounters reads this machine's disks' I/O counters through a
// no-access handle (the partition manager answers; nothing reaches the
// drives) and logs them.
func TestLiveDiskCounters(t *testing.T) {
	if testing.Short() {
		t.Skip("asks about the real drives")
	}
	var paths []string
	for _, v := range volumes.List() {
		if v.Available && !v.Network {
			paths = append(paths, v.Path)
		}
	}
	for _, d := range Discover(paths) {
		hd, err := openDevice(d.Path, noAccess)
		if err != nil {
			t.Logf("%s: %v", d.Path, err)
			continue
		}
		c, err := diskCounters(hd)
		t.Logf("%s (%s): reads=%d writes=%d read=%d written=%d err=%v", d.Path, d.Info.Kind, c.reads, c.writes, c.bytesRead, c.bytesWrit, err)
		_ = windows.CloseHandle(hd)
	}
}
