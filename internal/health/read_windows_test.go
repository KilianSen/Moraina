package health

import (
	"testing"

	"diskvis/internal/volumes"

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
