package health

import (
	"path/filepath"
	"testing"
	"time"
)

func kinds(as []Alert) []string {
	out := make([]string, 0, len(as))
	for _, a := range as {
		out = append(out, a.Kind)
	}
	return out
}

func TestAlertsOncePerChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), AlertsFileName)
	a := OpenAlerts(path)
	now := time.Unix(1_800_000_000, 0)
	h := Health{ID: "dA", Model: "Disk", SmartPassed: new(true), PercentUsed: new(79), Pending: new(int64(0)), Reallocated: new(int64(0))}

	if got := a.Check(&h, now); len(got) != 0 {
		t.Fatalf("healthy drive alerted: %v", kinds(got))
	}
	h.PercentUsed = new(81)
	h.Pending = new(int64(2))
	if got := kinds(a.Check(&h, now)); len(got) != 2 || got[0] != "wear" || got[1] != "pending" {
		t.Fatalf("wear and pending: %v", got)
	}
	if got := a.Check(&h, now.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("repeated: %v", kinds(got))
	}
	// A restart remembers.
	b := OpenAlerts(path)
	if got := b.Check(&h, now.Add(2*time.Hour)); len(got) != 0 {
		t.Fatalf("repeated after reload: %v", kinds(got))
	}
	// Further changes alert once each.
	h.PercentUsed = new(91)
	h.Pending = new(int64(3))
	h.SmartPassed = new(false)
	if got := kinds(b.Check(&h, now)); len(got) != 3 {
		t.Fatalf("failed, 90%%, more pending: %v", got)
	}
	// Pending going down and up again alerts again.
	h.Pending = new(int64(0))
	if got := b.Check(&h, now); len(got) != 0 {
		t.Fatalf("fewer pending alerted: %v", kinds(got))
	}
	h.Pending = new(int64(1))
	if got := kinds(b.Check(&h, now)); len(got) != 1 || got[0] != "pending" {
		t.Fatalf("pending again: %v", got)
	}
	// A reading without the counter keeps the last value.
	h.Pending = nil
	b.Check(&h, now)
	h.Pending = new(int64(1))
	if got := b.Check(&h, now); len(got) != 0 {
		t.Fatalf("missing reading reset the counter: %v", kinds(got))
	}
}

func TestAlertsNVMe(t *testing.T) {
	a := OpenAlerts("")
	now := time.Unix(1_800_000_000, 0)
	h := Health{
		ID: "dN", Protocol: ProtocolNVMe, SmartPassed: new(true), CriticalWarning: new(0),
		AvailableSpare: new(100), AvailableSpareThreshold: new(10), PercentUsed: new(100), MediaErrors: new(int64(0)),
	}
	// First look at an already worn drive: one alert.
	if got := kinds(a.Check(&h, now)); len(got) != 1 || got[0] != "wear" {
		t.Fatalf("first look: %v", got)
	}
	h.AvailableSpare = new(9)
	h.CriticalWarning = new(NVMeWarnSpare)
	h.SmartPassed = new(false)
	// The spare bit is told as "spare", not again as a warning.
	if got := kinds(a.Check(&h, now)); len(got) != 2 || got[0] != "failed" || got[1] != "spare" {
		t.Fatalf("spare: %v", got)
	}
	h.CriticalWarning = new(NVMeWarnSpare | NVMeWarnTemperature)
	if got := kinds(a.Check(&h, now)); len(got) != 1 || got[0] != "warning" {
		t.Fatalf("temperature bit: %v", got)
	}
	if got := a.Check(&Health{ID: "dZ"}, now); got != nil {
		t.Errorf("no data alerted: %v", kinds(got))
	}
}
