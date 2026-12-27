package health

import (
	"strings"
	"testing"

	"moraina/internal/diskmap"
	"moraina/internal/drive"
)

func titles(as []diskmap.Advice) string {
	out := make([]string, 0, len(as))
	for _, a := range as {
		out = append(out, a.Level+":"+a.Title)
	}
	return strings.Join(out, " | ")
}

func has(as []diskmap.Advice, level, title string) bool {
	for _, a := range as {
		if a.Level == level && strings.Contains(a.Title, title) {
			return true
		}
	}
	return false
}

func TestAdviceHealthy(t *testing.T) {
	h := Health{
		Protocol: ProtocolNVMe, SmartPassed: new(true), PercentUsed: new(3), Temperature: new(40),
		AvailableSpare: new(100), AvailableSpareThreshold: new(10), CriticalWarning: new(0), MediaErrors: new(int64(0)),
	}
	got := Advise(AdviceInput{Health: h, Kind: drive.KindSSD, OS: "windows"})
	if len(got) == 0 || got[0].Level != LevelOK || !has(got, LevelOK, "no problems") || !has(got, LevelOK, "3% of rated") {
		t.Errorf("healthy: %s", titles(got))
	}
	for _, a := range got {
		if a.Level != LevelOK {
			t.Errorf("unexpected %s", titles(got))
		}
	}
}

func TestAdviceWear(t *testing.T) {
	for used, level := range map[int]string{79: LevelOK, 80: LevelWarn, 100: LevelWarn, 130: LevelWarn} {
		got := Advise(AdviceInput{Health: Health{Protocol: ProtocolNVMe, PercentUsed: new(used), SmartPassed: new(true)}, Kind: drive.KindSSD})
		if !has(got, level, "endurance") {
			t.Errorf("%d%%: %s", used, titles(got))
		}
	}
	got := Advise(AdviceInput{Health: Health{PercentUsed: new(100)}})
	if !has(got, LevelWarn, "used up") {
		t.Errorf("100%%: %s", titles(got))
	}
	sum := Summary{DaysLeft: new(900)}
	got = Advise(AdviceInput{Health: Health{PercentUsed: new(20), SmartPassed: new(true)}, Summary: sum})
	if !strings.Contains(got[len(got)-1].Text, "2 years") {
		t.Errorf("estimate not mentioned: %+v", got)
	}
}

func TestAdviceNVMeWarnings(t *testing.T) {
	h := Health{
		Protocol: ProtocolNVMe, SmartPassed: new(false), CriticalWarning: new(NVMeWarnSpare | NVMeWarnReadOnly),
		AvailableSpare: new(5), AvailableSpareThreshold: new(10), PercentUsed: new(50),
	}
	got := Advise(AdviceInput{Health: h, Kind: drive.KindSSD})
	if got[0].Level != LevelWarn || !has(got, LevelWarn, "failing") || !has(got, LevelWarn, "critical warning") || !has(got, LevelWarn, "Spare blocks") {
		t.Errorf("warnings: %s", titles(got))
	}
	if has(got, LevelOK, "no problems") {
		t.Error("no problems claimed")
	}
	for _, a := range got {
		if strings.Contains(a.Title, "critical warning") && !strings.Contains(a.Text, "read-only") {
			t.Errorf("warning bits not explained: %s", a.Text)
		}
	}
}

func TestAdviceATASectors(t *testing.T) {
	h := Health{Protocol: ProtocolATA, SmartPassed: new(true), Reallocated: new(int64(8)), Pending: new(int64(2)), CRCErrors: new(int64(3)), Attributes: []Attribute{{ID: 5}}}
	base := &Sample{Pending: new(int64(1)), Reallocated: new(int64(8))}
	got := Advise(AdviceInput{Health: h, Kind: drive.KindHDD, Baseline: base})
	if !has(got, LevelWarn, "8 reallocated") || !has(got, LevelWarn, "2 pending") || !has(got, LevelInfo, "CRC") {
		t.Errorf("sectors: %s", titles(got))
	}
	for _, a := range got {
		grew := strings.Contains(a.Text, "grew from")
		if strings.Contains(a.Title, "pending") != grew && (strings.Contains(a.Title, "pending") || strings.Contains(a.Title, "reallocated")) {
			t.Errorf("growth wrong for %q: %s", a.Title, a.Text)
		}
	}
}

func TestAdviceTemperature(t *testing.T) {
	cases := []struct {
		h    Health
		kind drive.Kind
		hot  bool
	}{
		{Health{Temperature: new(59)}, drive.KindSSD, false},
		{Health{Temperature: new(60)}, drive.KindSSD, true},
		{Health{Temperature: new(50)}, drive.KindHDD, true},
		{Health{Temperature: new(49)}, drive.KindHDD, false},
		{Health{Temperature: new(70), TempWarning: new(82)}, drive.KindSSD, false},
		{Health{Temperature: new(83), TempWarning: new(82)}, drive.KindSSD, true},
		// A drive of unknown kind (a USB hard disk) is held to the hard
		// disk default, or its own limit.
		{Health{Temperature: new(52)}, drive.KindUnknown, true},
		{Health{Temperature: new(52)}, "", true},
		{Health{Temperature: new(49)}, drive.KindUnknown, false},
		{Health{Temperature: new(52), TempWarning: new(55)}, drive.KindUnknown, false},
		{Health{Temperature: new(56), TempWarning: new(55)}, drive.KindUnknown, true},
	}
	for _, c := range cases {
		got := Advise(AdviceInput{Health: c.h, Kind: c.kind})
		if has(got, LevelWarn, "Running hot") != c.hot {
			t.Errorf("%d °C (%s, limit %v): %s", *c.h.Temperature, c.kind, c.h.TempWarning, titles(got))
		}
	}
}

func TestAdviceUnreadable(t *testing.T) {
	got := Advise(AdviceInput{Health: Health{NeedsAdmin: true}, OS: "windows"})
	if len(got) != 1 || got[0].Title != "Needs administrator rights" || got[0].Command != "winget install smartmontools.smartmontools" {
		t.Errorf("windows unelevated: %+v", got)
	}
	got = Advise(AdviceInput{Health: Health{}, OS: "darwin"})
	if len(got) != 1 || got[0].Command != "brew install smartmontools" {
		t.Errorf("mac without smartctl: %+v", got)
	}
	got = Advise(AdviceInput{Health: Health{Smartctl: "/usr/sbin/smartctl", NeedsAdmin: true, Device: "/dev/sda"}, OS: "linux"})
	if len(got) != 1 || got[0].Command != "sudo smartctl -a /dev/sda" {
		t.Errorf("linux with smartctl, not root: %+v", got)
	}
	got = Advise(AdviceInput{Health: Health{Virtual: true}, OS: "linux"})
	if len(got) != 1 || got[0].Title != "Virtual disk" || got[0].Level != LevelOK {
		t.Errorf("virtual: %+v", got)
	}
	got = Advise(AdviceInput{Health: Health{Asleep: true, Smartctl: "smartctl"}, OS: "linux"})
	if len(got) != 1 || !strings.Contains(got[0].Title, "asleep") {
		t.Errorf("asleep: %+v", got)
	}
	got = Advise(AdviceInput{Health: Health{}, OS: "linux"})
	if got[0].Command != "sudo apt install smartmontools" {
		t.Errorf("linux without smartctl: %+v", got)
	}
	// Some data but no attributes and no smartctl: a hint for more.
	got = Advise(AdviceInput{Health: Health{Protocol: ProtocolATA, Temperature: new(30)}, OS: "linux"})
	if !has(got, LevelInfo, "smartmontools") {
		t.Errorf("partial data: %s", titles(got))
	}
}

// The NVMe temperature bit is a temperature warning, not a failing drive
// nor a critical warning.
func TestAdviceTemperatureBit(t *testing.T) {
	h := Health{Protocol: ProtocolNVMe, CriticalWarning: new(NVMeWarnTemperature), SmartPassed: new(true), Temperature: new(45), PercentUsed: new(3)}
	got := Advise(AdviceInput{Health: h, Kind: drive.KindSSD})
	if has(got, LevelWarn, "critical warning") || has(got, LevelWarn, "failing") || !has(got, LevelWarn, "temperature limits") {
		t.Errorf("temperature bit: %s", titles(got))
	}
	h.Temperature = nil
	if got := Advise(AdviceInput{Health: h, Kind: drive.KindSSD}); !has(got, LevelWarn, "temperature limits") {
		t.Errorf("temperature bit without a temperature: %s", titles(got))
	}
	h.ReportedUncorrectable = new(int64(2))
	if got := Advise(AdviceInput{Health: h, Kind: drive.KindSSD}); !has(got, LevelWarn, "2 reported uncorrectable errors") {
		t.Errorf("reported uncorrectable: %s", titles(got))
	}
}

// A disk left unread so as not to wake it, and a smartctl refused as
// root, are explained rather than met with "install smartmontools".
func TestAdviceNotWokenAndRefused(t *testing.T) {
	got := Advise(AdviceInput{Health: Health{Protocol: ProtocolATA, NotWoken: true, NeedsAdmin: true}, Kind: drive.KindHDD, OS: "windows"})
	if !has(got, LevelInfo, "keep the disk asleep") {
		t.Errorf("not woken: %s", titles(got))
	}
	// Elevated, a USB disk whose power mode is unknown: not "administrator".
	got = Advise(AdviceInput{Health: Health{Protocol: ProtocolATA, NotWoken: true}, Kind: drive.KindHDD, OS: "linux", Elevated: true})
	if !has(got, LevelInfo, "keep the disk asleep") || strings.Contains(got[0].Text, "administrator") {
		t.Errorf("not woken, elevated: %+v", got)
	}
	got = Advise(AdviceInput{Health: Health{Protocol: ProtocolUnknown, SmartctlRefused: "/opt/homebrew/sbin/smartctl"}, OS: "darwin", Elevated: true})
	if !has(got, LevelInfo, "not used as root") || got[0].Command != "sudo port install smartmontools" || !strings.Contains(got[0].Text, "/opt/homebrew/sbin/smartctl") {
		t.Errorf("refused smartctl: %+v", got)
	}
}
