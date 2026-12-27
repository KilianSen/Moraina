package health

import (
	"errors"
	"testing"

	"moraina/internal/drive"
	"moraina/internal/volumes"

	"golang.org/x/sys/windows"
)

func TestATAStandby(t *testing.T) {
	for count, want := range map[byte]bool{0x00: true, 0x01: true, 0x40: true, 0x41: true, 0x80: false, 0x81: false, 0x82: false, 0x83: false, 0xFF: false} {
		if got := ataStandby(count); got != want {
			t.Errorf("ataStandby(%#02x) = %v", count, got)
		}
	}
}

// TestLiveDevicePowerState asks the power manager about this machine's
// drives through a no-access handle (it sends nothing to them) and logs
// the answers.
func TestLiveDevicePowerState(t *testing.T) {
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
		on, ok := devicePowerOn(hd)
		t.Logf("%s (%s, %s): on=%v answered=%v", d.Path, d.Info.Bus, d.Info.Kind, on, ok)
		_ = windows.CloseHandle(hd)
	}
}

// TestATAEchoedRegisters: a driver that completes the pass-through
// without writing the drive's registers back leaves the input in the
// buffer; that must read as unknown, not as "passed" or "standby".
func TestATAEchoedRegisters(t *testing.T) {
	// SMART RETURN STATUS as sent: features DAh, count 1, LBA 1, 4Fh, C2h,
	// device A0h, command B0h.
	echo := [8]byte{0xDA, 1, 1, 0x4F, 0xC2, 0xA0, ataCmdSMART}
	if _, err := smartStatusOf(echo); err == nil {
		t.Error("echoed SMART RETURN STATUS read as an answer")
	}
	if _, err := smartStatusOf([8]byte{0xDA, 1, 1, 0x4F, 0xC2, 0xA0, 0}); err == nil {
		t.Error("status 0 read as an answer")
	}
	if ok, err := smartStatusOf([8]byte{0, 0, 0, 0x4F, 0xC2, 0xA0, 0x50}); err != nil || !ok {
		t.Errorf("passed answer = %v, %v", ok, err)
	}
	if ok, err := smartStatusOf([8]byte{0, 0, 0, 0xF4, 0x2C, 0xA0, 0x50}); err != nil || ok {
		t.Errorf("failed answer = %v, %v", ok, err)
	}
	// CHECK POWER MODE: the count register is sent with a seed that is no
	// valid answer.
	if _, err := powerModeOf([8]byte{0, powerModeSeed, 0, 0, 0, 0xA0, 0x50}); err == nil {
		t.Error("unchanged count register read as a power mode")
	}
	if m, err := powerModeOf([8]byte{0, 0xFF, 0, 0, 0, 0xA0, 0x50}); err != nil || m != 0xFF {
		t.Errorf("active answer = %#x, %v", m, err)
	}
	if ataStandby(powerModeSeed) {
		t.Error("the seed must not be a standby state")
	}
	if registersReturned([8]byte{0, 0, 0, 0, 0, 0xA0, ataCmdCheckPowerMode}, ataCmdCheckPowerMode) {
		t.Error("echoed CHECK POWER MODE command byte accepted as status")
	}
}

// A CHECK POWER MODE that gives no usable answer leaves the power mode
// unknown, never "awake".
func TestPowerAnswer(t *testing.T) {
	for _, err := range []error{errNoRegisters, windows.ERROR_INVALID_FUNCTION, errors.New("the drive rejected the command")} {
		if asleep, _, unsure := powerAnswer(0xFF, err); asleep || !unsure {
			t.Errorf("%v: asleep %v, unsure %v", err, asleep, unsure)
		}
	}
	if asleep, how, unsure := powerAnswer(0x00, nil); !asleep || unsure || how != "check-power-mode" {
		t.Errorf("standby: %v %q %v", asleep, how, unsure)
	}
	if asleep, _, unsure := powerAnswer(0xFF, nil); asleep || unsure {
		t.Errorf("active: %v %v", asleep, unsure)
	}
}

// Elevated, an idle disk behind a USB bridge whose ATA pass-through fails
// is not marked not woken: SAT asks its power mode, sending nothing else
// while that is unknown.
func TestWakeDecisionUSBBridge(t *testing.T) {
	hdd := Device{Path: `\\.\PhysicalDrive2`, Info: drive.Info{Bus: "USB", Kind: drive.KindUnknown}}
	idle := func() bool { return false }
	h := Health{bridge: Bridge{Kind: BridgeUnknown}}
	if asleep, _, mayWake := wakeDecision(&h, hdd, false, "", true, idle); asleep || mayWake || h.NotWoken || len(h.Notes) != 0 {
		t.Fatalf("bridge: asleep %v, mayWake %v, %+v", asleep, mayWake, h)
	}
	// In use: read natively, even without smartctl (satRead still asks
	// CHECK POWER MODE first).
	h = Health{bridge: Bridge{Kind: BridgeUnknown}}
	if asleep, _, mayWake := wakeDecision(&h, hdd, false, "", true, func() bool { return true }); asleep || !mayWake || h.NotWoken {
		t.Fatalf("bridge in use: asleep %v, mayWake %v, %+v", asleep, mayWake, h)
	}
	// Idle, only the SAT path is taken; in use, everything.
	if !usbGated(Bridge{Kind: BridgeUnknown}, false) || usbGated(Bridge{Kind: BridgeUnknown}, true) || usbGated(Bridge{}, false) {
		t.Error("usbGated")
	}
	// Unelevated it cannot be asked any way: not woken, as before.
	h = Health{bridge: Bridge{Kind: BridgeUnknown}}
	if _, _, mayWake := wakeDecision(&h, hdd, false, "denied", true, idle); mayWake || !h.NotWoken {
		t.Errorf("denied: mayWake %v, %+v", mayWake, h)
	}
	// Not behind a bridge: the activity decides.
	h = Health{}
	if _, _, mayWake := wakeDecision(&h, hdd, false, "", true, idle); mayWake || !h.NotWoken {
		t.Errorf("no bridge, idle: mayWake %v, %+v", mayWake, h)
	}
	h = Health{}
	if _, _, mayWake := wakeDecision(&h, hdd, false, "", true, func() bool { return true }); !mayWake || h.NotWoken {
		t.Errorf("no bridge, in use: mayWake %v, %+v", mayWake, h)
	}

	// Then SAT: active is read, standby is left alone, unknown is left
	// to Read.
	d := newFakeDrive()
	h = Health{bridge: Bridge{Kind: BridgeUnknown}}
	applySAT(&h, d.send, false)
	if !h.HasData() || h.Asleep || h.powerUnknown {
		t.Errorf("active: %+v", h)
	}
	d = newFakeDrive()
	d.power = 0x00
	h = Health{bridge: Bridge{Kind: BridgeUnknown}}
	applySAT(&h, d.send, false)
	if !h.Asleep || h.HasData() || len(d.sent) != 1 {
		t.Errorf("standby: sent %d, %+v", len(d.sent), h)
	}
	d = newFakeDrive()
	d.noPowerRegs = true
	h = Health{bridge: Bridge{Kind: BridgeUnknown}}
	applySAT(&h, d.send, false)
	if !h.powerUnknown || h.NotWoken || h.HasData() || len(d.sent) != 1 {
		t.Errorf("unknown: sent %d, %+v", len(d.sent), h)
	}
}
