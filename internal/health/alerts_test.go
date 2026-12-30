package health

import (
	"path/filepath"
	"testing"
	"time"

	"moraina/internal/drive"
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
	if got := kinds(a.Check(&h, now)); len(got) != 1 || got[0] != "temperature" {
		t.Fatalf("temperature bit: %v", got)
	}
	h.CriticalWarning = new(NVMeWarnSpare | NVMeWarnReliability)
	if got := kinds(a.Check(&h, now)); len(got) != 1 || got[0] != "warning" {
		t.Fatalf("reliability bit: %v", got)
	}
	if got := a.Check(&Health{ID: "dZ"}, now); got != nil {
		t.Errorf("no data alerted: %v", kinds(got))
	}
}

// A reading without a verdict, spare figures or critical warning keeps
// what was known: failed, then (no verdict), then failed alerts once.
func TestAlertsMissingVerdictKeepsState(t *testing.T) {
	a := OpenAlerts("")
	now := time.Unix(1_800_000_000, 0)
	failing := Health{
		ID: "dF", Model: "Disk", SmartPassed: new(false), CriticalWarning: new(NVMeWarnReliability),
		AvailableSpare: new(5), AvailableSpareThreshold: new(10), Temperature: new(40),
	}
	if got := kinds(a.Check(&failing, now)); len(got) != 3 {
		t.Fatalf("first look: %v", got)
	}
	unread := Health{ID: "dF", Model: "Disk", Temperature: new(41)} // data, but no verdict
	if got := a.Check(&unread, now.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("no verdict alerted: %v", kinds(got))
	}
	if got := a.Check(&failing, now.Add(2*time.Hour)); len(got) != 0 {
		t.Fatalf("failed again after a reading without a verdict: %v", kinds(got))
	}
}

// The NVMe temperature bit does not fail the drive; it alerts once per hot
// spell, at most once a day.
func TestAlertsTemperatureCooldown(t *testing.T) {
	a := OpenAlerts("")
	now := time.Unix(1_800_000_000, 0)
	var l NVMeSMARTLog
	l.CriticalWarning = NVMeWarnTemperature
	l.Temperature = 80
	h := Health{ID: "dT", Model: "Hot SSD"}
	applyNVMeLog(&h, l)
	if h.SmartPassed == nil || !*h.SmartPassed {
		t.Fatal("the temperature bit failed the drive")
	}
	if got := kinds(a.Check(&h, now)); len(got) != 1 || got[0] != "temperature" {
		t.Fatalf("hot: %v", got)
	}
	if got := a.Check(&h, now.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("still hot alerted again: %v", kinds(got))
	}
	cool := h
	cool.CriticalWarning = new(0)
	a.Check(&cool, now.Add(2*time.Hour))
	if got := a.Check(&h, now.Add(3*time.Hour)); len(got) != 0 {
		t.Fatalf("hot again within the cooldown alerted: %v", kinds(got))
	}
	a.Check(&cool, now.Add(4*time.Hour))
	if got := kinds(a.Check(&h, now.Add(30*time.Hour))); len(got) != 1 || got[0] != "temperature" {
		t.Fatalf("hot after the cooldown: %v", got)
	}
	// A reading without temperature information keeps the spell going.
	none := Health{ID: "dT", Model: "Hot SSD", PowerOnHours: new(int64(5))}
	a.Check(&none, now.Add(31*time.Hour))
	if got := a.Check(&h, now.Add(60*time.Hour)); len(got) != 0 {
		t.Fatalf("an unread temperature ended the spell: %v", kinds(got))
	}
}

func TestAlertsWithLimits(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	// New bad sectors off: tracked, not alerted.
	a := OpenAlerts("")
	h := Health{ID: "dB", Model: "Disk", SmartPassed: new(true), Pending: new(int64(2)), Temperature: new(52)}
	lim := Limits{Wear: 80}
	if got := a.CheckWith(&h, AlertInput{Kind: drive.KindHDD, Limits: lim}, now); len(got) != 0 {
		t.Fatalf("alerted with new sectors off: %v", kinds(got))
	}
	// Turned on later: old news is not told.
	lim.NewSectors = true
	if got := a.CheckWith(&h, AlertInput{Kind: drive.KindHDD, Limits: lim}, now); len(got) != 0 {
		t.Fatalf("old sectors alerted: %v", kinds(got))
	}
	// A temperature limit of the user's, for its kind only.
	lim.TempSSD = 50
	if got := a.CheckWith(&h, AlertInput{Kind: drive.KindHDD, Limits: lim}, now); len(got) != 0 {
		t.Fatalf("SSD limit applied to a hard disk: %v", kinds(got))
	}
	lim.TempHDD = 50
	if got := kinds(a.CheckWith(&h, AlertInput{Kind: drive.KindHDD, Limits: lim}, now)); len(got) != 1 || got[0] != "temperature" {
		t.Fatalf("user temperature limit: %v", got)
	}
	// A wear limit of 60 alerts at 60 and 70.
	s := OpenAlerts("")
	w := Health{ID: "dW", Model: "SSD", PercentUsed: new(61)}
	if got := kinds(s.CheckWith(&w, AlertInput{Limits: Limits{Wear: 60}}, now)); len(got) != 1 || got[0] != "wear" {
		t.Fatalf("wear 61 of 60: %v", got)
	}
	w.PercentUsed = new(69)
	if got := s.CheckWith(&w, AlertInput{Limits: Limits{Wear: 60}}, now); len(got) != 0 {
		t.Fatalf("wear 69 repeated: %v", kinds(got))
	}
	w.PercentUsed = new(70)
	if got := kinds(s.CheckWith(&w, AlertInput{Limits: Limits{Wear: 60}}, now)); len(got) != 1 {
		t.Fatalf("wear 70: %v", got)
	}
}

func TestAlertsVerdictChange(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := OpenAlerts("")
	h := Health{ID: "dV", Model: "Disk", SmartPassed: new(true)}
	on := Limits{Wear: 80, VerdictChange: true}
	check := func(v VerdictLevel, lim Limits) []string {
		return kinds(a.CheckWith(&h, AlertInput{Limits: lim, Verdict: v}, now))
	}
	if got := check(VerdictGood, on); len(got) != 0 {
		t.Fatalf("first verdict alerted: %v", got)
	}
	if got := check(VerdictUnknown, on); len(got) != 0 {
		t.Fatalf("unknown alerted: %v", got)
	}
	if got := check(VerdictGood, on); len(got) != 0 {
		t.Fatalf("good, unknown, good alerted: %v", got)
	}
	if got := check(VerdictWatch, on); len(got) != 1 || got[0] != "verdict" {
		t.Fatalf("good to watch: %v", got)
	}
	// Off: remembered, not told.
	if got := check(VerdictReplace, Limits{Wear: 80}); len(got) != 0 {
		t.Fatalf("verdict alerts off: %v", got)
	}
	if got := check(VerdictReplace, on); len(got) != 0 {
		t.Fatalf("same verdict alerted: %v", got)
	}
}
