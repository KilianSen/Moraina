package health

import (
	"cmp"
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"time"

	"moraina/internal/drive"
)

// NativeTimeout bounds the native reader: a device query can block while a
// hard disk spins up, or forever on a broken USB bridge.
const NativeTimeout = 10 * time.Second

// Read returns what is known about the health of dev: what the OS answers
// natively first, then, if that was not everything and smartctl is given
// (see FindSmartctl), what smartctl adds. It always returns within
// NativeTimeout plus SmartctlTimeout; what could not be read is explained
// in Notes.
func Read(ctx context.Context, dev Device, smartctl string) Health {
	h := readNativeTimeout(ctx, dev)
	h.Device = dev.Path
	h.Smartctl = smartctl
	if smartctl == "" {
		h.SmartctlRefused = refusedSmartctlOnce()
	}
	if IsVirtual(dev) {
		// Nothing to read: no SMART behind a virtual disk.
		h.Virtual, h.NeedsAdmin, h.Notes = true, false, nil
		if strings.EqualFold(dev.Info.Bus, "Storage Spaces") {
			h.behind = behindSpaces
			if dev.Member != "" {
				h.behind = behindSpacesMembers
			}
		}
		finish(&h, dev)
		return h
	}
	if dev.Member != "" {
		h.note("Part of " + dev.Member + ": the volumes on it lie on all of its drives.")
	}
	// Windows' storage management may send SMART to the drive: not while
	// its power mode is unknown.
	if !h.complete() && !h.Asleep && !h.NotWoken && !h.powerUnknown {
		readPlatform(ctx, dev, &h)
	}
	if askSmartctl(&h, smartctl) {
		if sd := SmartctlDevice(runtime.GOOS, dev.Path); sd != "" {
			s, err := RunSmartctlType(ctx, smartctl, sd, h.bridge.SmartctlType())
			switch {
			case errors.Is(err, errNeedsAdmin):
				h.NeedsAdmin = true
				h.note("smartctl needs administrator (root) rights to read this drive.")
			case errors.Is(err, ErrAsleep):
				h.Asleep = true
				h.note(ErrAsleep.Error())
			case err != nil:
				h.note("smartctl: " + err.Error())
			default:
				merge(&h, s)
			}
		}
	}
	switch {
	case h.HasData() || h.Asleep || h.NotWoken || h.NeedsAdmin:
	case h.powerUnknown:
		notePowerUnknown(&h)
	case h.bridge.IsUSB():
		noteBridge(&h, h.bridge, smartctl)
	}
	finish(&h, dev)
	return h
}

// askSmartctl reports whether smartctl is to read the drive after the
// native reader: it got less than everything, and the drive is not left
// alone. A disk not woken, or whose power mode the native reader could
// not learn while it is not in use, is not handed to smartctl: its
// -n standby relies on CHECK POWER MODE too, and where that gets no
// answer smartctl prints "CHECK POWER MODE not implemented, ignoring -n
// option" (or "returned unknown value") and reads the drive anyway,
// spinning it up. Where the power mode is known, -n standby is what keeps
// smartctl off a disk that went to sleep since.
func askSmartctl(h *Health, smartctl string) bool {
	return !h.complete() && smartctl != "" && !h.NotWoken && !h.powerUnknown
}

// notePowerUnknown marks a drive not read because its power mode could not
// be learned and it showed no I/O: like a disk not woken, it keeps its
// last figures and is read while it is in use. smartctl is not asked
// either (see Read).
func notePowerUnknown(h *Health) {
	h.NotWoken = true
	why := "the drive does not report whether it is spinning"
	if runtime.GOOS == "darwin" {
		why = "macOS does not report whether the disk is spinning"
	} else if h.bridge.IsUSB() {
		why = "the USB bridge does not report whether the disk is spinning"
	}
	h.note("Not read: " + why + ", and reading it, smartctl included, could spin it up. It is read while it is in use.")
}

// refusedSmartctlOnce is RefusedSmartctl, looked up once: it can change
// only with an install, and elevation only with a restart.
var refusedSmartctlOnce = sync.OnceValue(RefusedSmartctl)

// ReadTimeout bounds a whole Read: the native reader, smartctl, and the
// time either takes to be given up on.
const ReadTimeout = NativeTimeout + SmartctlTimeout + 5*time.Second

// Reader reads devices like Read, but never two reads of one device at a
// time, and never longer than ReadTimeout: a read that does not return
// (a device stuck in the OS, a smartctl stuck in uninterruptible I/O) is
// left behind, and the device is skipped until it returns. It is safe for
// concurrent use; the zero value is ready.
type Reader struct {
	mu   sync.Mutex
	busy map[string]bool
	// read replaces Read in tests.
	read func(ctx context.Context, dev Device, smartctl string) Health
}

// Read reads dev, or explains in Notes why it did not: an earlier read of
// it has not returned yet, or this one did not by ctx's deadline (or
// ReadTimeout).
func (r *Reader) Read(ctx context.Context, dev Device, smartctl string) Health {
	key := strings.ToLower(dev.Path)
	r.mu.Lock()
	if r.busy[key] {
		r.mu.Unlock()
		return unanswered(dev, smartctl, "The previous reading of this drive has not finished: it is stuck, so the drive was not asked again.")
	}
	if r.busy == nil {
		r.busy = map[string]bool{}
	}
	r.busy[key] = true
	read := r.read
	r.mu.Unlock()
	if read == nil {
		read = Read
	}

	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	ch := make(chan Health, 1)
	go func() {
		h := read(ctx, dev, smartctl)
		r.mu.Lock()
		delete(r.busy, key)
		r.mu.Unlock()
		ch <- h
	}()
	select {
	case h := <-ch:
		return h
	case <-ctx.Done():
		return unanswered(dev, smartctl, "The drive did not answer in time.")
	}
}

// unanswered is the reading of a device that was not read.
func unanswered(dev Device, smartctl, why string) Health {
	h := Health{Device: dev.Path, Protocol: ProtocolUnknown, Smartctl: smartctl}
	h.note(why)
	finish(&h, dev)
	return h
}

// mayRotate reports whether dev may be a spinning disk: the OS says so, or
// does not know (USB bridges, some RAID drivers). An SSD has nothing to
// spin up.
func mayRotate(dev Device) bool {
	return dev.Info.Kind != drive.KindSSD
}

// IsVirtual reports whether dev is a virtual disk: Hyper-V's, virtio,
// a loop device or RAM disk.
func IsVirtual(dev Device) bool {
	if strings.EqualFold(dev.Info.Bus, "Virtual") || strings.EqualFold(dev.Info.Bus, "Storage Spaces") {
		return true
	}
	name := dev.Path[strings.LastIndexAny(dev.Path, `/\`)+1:]
	for _, p := range []string{"loop", "ram", "zram", "nbd"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return strings.Contains(strings.ToLower(dev.Info.Model), "virtual disk")
}

// readNativeTimeout runs readNative, giving up after NativeTimeout. A
// query that does not return is cancelled where the OS can (Windows:
// CancelSynchronousIo, see runNative); otherwise its goroutine stays until
// the OS lets go.
func readNativeTimeout(ctx context.Context, dev Device) Health {
	ctx, cancel := context.WithTimeout(ctx, NativeTimeout)
	defer cancel()
	ch := make(chan Health, 1)
	stop := runNative(dev, ch)
	select {
	case h := <-ch:
		return h
	case <-ctx.Done():
		stop()
		h := Health{Device: dev.Path, Protocol: ProtocolUnknown}
		h.note("The drive did not answer in time.")
		return h
	}
}

// merge fills what h lacks from s (smartctl's reading).
func merge(h *Health, s Health) {
	str := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}
	str(&h.Model, s.Model)
	if s.Model != h.Model {
		str(&h.DriveModel, s.Model)
	}
	str(&h.Serial, s.Serial)
	str(&h.Firmware, s.Firmware)
	if h.Protocol == ProtocolUnknown || h.Protocol == "" || (h.Protocol == ProtocolSCSI && s.Protocol != ProtocolUnknown) {
		h.Protocol = s.Protocol
	}
	if h.Capacity == 0 {
		h.Capacity = s.Capacity
	}
	ints := []struct{ dst, src **int }{
		{&h.Temperature, &s.Temperature},
		{&h.TempWarning, &s.TempWarning},
		{&h.TempCritical, &s.TempCritical},
		{&h.AvailableSpare, &s.AvailableSpare},
		{&h.AvailableSpareThreshold, &s.AvailableSpareThreshold},
		{&h.CriticalWarning, &s.CriticalWarning},
	}
	for _, p := range ints {
		if *p.dst == nil {
			*p.dst = *p.src
		}
	}
	if h.dataFromAttrs && (s.DataWritten != nil || s.DataRead != nil) {
		// The native reader guessed the unit of 241/242; smartctl knows
		// it. Each is replaced only when smartctl has it, so a value
		// smartctl lacks is not lost.
		h.DataWritten = cmp.Or(s.DataWritten, h.DataWritten)
		h.DataRead = cmp.Or(s.DataRead, h.DataRead)
		h.dataFromAttrs = false
	}
	if h.PercentUsed == nil && s.PercentUsed != nil {
		h.PercentUsed, h.WearSource = s.PercentUsed, s.WearSource
	}
	int64s := []struct{ dst, src **int64 }{
		{&h.PowerOnHours, &s.PowerOnHours},
		{&h.PowerCycles, &s.PowerCycles},
		{&h.UnsafeShutdowns, &s.UnsafeShutdowns},
		{&h.DataRead, &s.DataRead},
		{&h.DataWritten, &s.DataWritten},
		{&h.MediaErrors, &s.MediaErrors},
		{&h.ErrorLogEntries, &s.ErrorLogEntries},
		{&h.Reallocated, &s.Reallocated},
		{&h.Pending, &s.Pending},
		{&h.Uncorrectable, &s.Uncorrectable},
		{&h.ReportedUncorrectable, &s.ReportedUncorrectable},
		{&h.CRCErrors, &s.CRCErrors},
	}
	for _, p := range int64s {
		if *p.dst == nil {
			*p.dst = *p.src
		}
	}
	// The drive's verdict: a failure from either source counts.
	if s.SmartPassed != nil && (h.SmartPassed == nil || !*s.SmartPassed) {
		h.SmartPassed = s.SmartPassed
	}
	if len(h.Attributes) == 0 {
		h.Attributes = s.Attributes
	}
	if s.Source != SourceNone {
		if h.Source == SourceNative {
			h.Source = SourceBoth
		} else {
			h.Source = s.Source
		}
		// smartctl read it: what the native reader lacked is not missing.
		h.NeedsAdmin = false
	}
	for _, n := range s.Notes {
		h.note(n)
	}
	for _, m := range s.Methods {
		h.method(m)
	}
}

// finish fills in what follows from the rest: the protocol from the bus,
// the ID, a model from the OS.
func finish(h *Health, dev Device) {
	if h.Model == "" {
		h.Model = dev.Info.Model
	}
	if h.Protocol == "" || h.Protocol == ProtocolUnknown {
		switch strings.ToUpper(dev.Info.Bus) {
		case "NVME":
			h.Protocol = ProtocolNVMe
		case "SATA", "ATA", "ATAPI":
			h.Protocol = ProtocolATA
		default:
			h.Protocol = ProtocolUnknown
		}
	}
	// The ID is made from what the OS reports, which a sleeping drive
	// reports too: not from what only the drive tells while awake.
	serial := h.Serial
	if h.hasOSIdentity {
		serial = h.osSerial
	}
	h.ID = DeviceID(h.Model, serial, dev.Path)
	h.HasSerial = h.Serial != ""
	if h.Attributes == nil {
		h.Attributes = []Attribute{}
	}
	if h.Notes == nil {
		h.Notes = []string{}
	}
	if h.Methods == nil {
		h.Methods = []string{}
	}
}
