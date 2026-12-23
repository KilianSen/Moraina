package health

import (
	"context"
	"encoding/json"
	"runtime"
	"testing"

	"diskvis/internal/volumes"
)

// TestLiveRead reads the drives of this machine and logs what it gets,
// with and without smartctl; it asserts nothing about the hardware. The
// serial number is never logged.
func TestLiveRead(t *testing.T) {
	if testing.Short() {
		t.Skip("reads the real drives")
	}
	var paths []string
	for _, v := range volumes.List() {
		if v.Available && !v.Network {
			paths = append(paths, v.Path)
		}
	}
	disks := Discover(paths)
	t.Logf("%d volumes on %d disks", len(paths), len(disks))
	smartctl := FindSmartctl()
	t.Logf("smartctl: %q", smartctl)
	for _, d := range disks {
		runs := []string{""}
		if smartctl != "" {
			runs = append(runs, smartctl)
		}
		for _, sc := range runs {
			h := Read(context.Background(), d.Device, sc)
			if h.ID == "" {
				t.Errorf("%s: no ID", d.Path)
			}
			h.Serial = redact(h.Serial)
			b, _ := json.MarshalIndent(h, "", "  ")
			t.Logf("%s (%v, bus %s, kind %s) smartctl=%q:\n%s", d.Path, d.Volumes, d.Info.Bus, d.Info.Kind, sc, b)
			adv := Advise(AdviceInput{Health: h, Kind: d.Info.Kind, OS: runtime.GOOS})
			for _, a := range adv {
				t.Logf("  advice [%s] %s: %s", a.Level, a.Title, a.Text)
			}
		}
	}
}

func redact(s string) string {
	if s == "" {
		return ""
	}
	return "<redacted>"
}
