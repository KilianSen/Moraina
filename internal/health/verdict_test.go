package health

import (
	"slices"
	"strings"
	"testing"

	"moraina/internal/drive"
)

func reasonText(v Verdict) string {
	parts := make([]string, 0, len(v.Reasons))
	for _, r := range v.Reasons {
		parts = append(parts, string(r.Level)+": "+r.Text)
	}
	return strings.Join(parts, "\n")
}

func TestJudge(t *testing.T) {
	healthyNVMe := Health{
		Protocol: ProtocolNVMe, Temperature: new(41), PercentUsed: new(3), AvailableSpare: new(100),
		AvailableSpareThreshold: new(10), CriticalWarning: new(0), MediaErrors: new(int64(0)), SmartPassed: new(true),
	}
	hdd := func(mod func(*Health)) Health {
		h := Health{
			Protocol: ProtocolATA, Temperature: new(38), SmartPassed: new(true),
			Reallocated: new(int64(0)), Pending: new(int64(0)), Uncorrectable: new(int64(0)),
		}
		mod(&h)
		return h
	}
	for _, c := range []struct {
		name     string
		in       AdviceInput
		want     VerdictLevel
		contains string
	}{
		{"healthy nvme", AdviceInput{Health: healthyNVMe, Kind: drive.KindSSD}, VerdictGood, "health check passed and it has no media errors"},
		{"nothing read", AdviceInput{Health: Health{Model: "USB"}}, VerdictUnknown, "Neither the system nor smartctl"},
		{"not woken", AdviceInput{Health: Health{NotWoken: true}}, VerdictUnknown, "so as not to wake"},
		{"asleep", AdviceInput{Health: Health{Asleep: true}}, VerdictUnknown, "asleep"},
		{"virtual", AdviceInput{Health: Health{Virtual: true}}, VerdictUnknown, "virtual disk"},
		{"needs admin", AdviceInput{Health: Health{NeedsAdmin: true}}, VerdictUnknown, "administrators"},
		{"temperature only", AdviceInput{Health: Health{Temperature: new(35)}, Kind: drive.KindHDD}, VerdictUnknown, "Only the temperature"},
		{"hot with temperature only", AdviceInput{Health: Health{Temperature: new(55)}, Kind: drive.KindHDD}, VerdictWatch, "55 °C, at or above 50 °C (hard disks)"},
		{"smart failed", AdviceInput{Health: hdd(func(h *Health) { h.SmartPassed = new(false) })}, VerdictReplace, "SMART) failed"},
		{"pending", AdviceInput{Health: hdd(func(h *Health) { h.Pending = new(int64(4)) })}, VerdictWatch, "4 sectors could not be read and are waiting to be remapped: back up this drive."},
		{"one pending", AdviceInput{Health: hdd(func(h *Health) { h.Pending = new(int64(1)) })}, VerdictWatch, "1 sector could not be read and is waiting"},
		{"many pending", AdviceInput{Health: hdd(func(h *Health) { h.Pending = new(int64(12)) })}, VerdictReplace, "12 sectors"},
		{
			"pending grew", AdviceInput{
				Health:   hdd(func(h *Health) { h.Pending = new(int64(4)) }),
				Baseline: &Sample{Pending: new(int64(1))},
			}, VerdictReplace, "Up from 1 within the last month",
		},
		{"reallocated", AdviceInput{Health: hdd(func(h *Health) { h.Reallocated = new(int64(8)) })}, VerdictWatch, "8 sectors went bad and were replaced"},
		{"many reallocated", AdviceInput{Health: hdd(func(h *Health) { h.Reallocated = new(int64(150)) })}, VerdictReplace, "150 sectors"},
		{"reported uncorrectable", AdviceInput{Health: hdd(func(h *Health) { h.ReportedUncorrectable = new(int64(2)) })}, VerdictWatch, "2 reads could not be corrected"},
		{"crc only", AdviceInput{Health: hdd(func(h *Health) { h.CRCErrors = new(int64(3)) })}, VerdictGood, "cable"},
		{
			"prefail attribute", AdviceInput{Health: hdd(func(h *Health) {
				h.Attributes = []Attribute{{ID: 5, Name: "Reallocated_Sector_Ct", Value: 5, Thresh: 10, Failing: true}}
			})}, VerdictReplace, "attribute 5 (Reallocated_Sector_Ct)",
		},
		{
			"age attribute", AdviceInput{Health: hdd(func(h *Health) {
				h.Attributes = []Attribute{{ID: 190, Name: "Airflow_Temperature_Cel", Value: 30, Thresh: 40, Failing: true}}
			})}, VerdictWatch, "age or heavy use",
		},
		{"wear 85", AdviceInput{Health: Health{PercentUsed: new(85), SmartPassed: new(true)}, Kind: drive.KindSSD}, VerdictWatch, "85% of its rated endurance is used: plan"},
		{"wear 85 under a higher limit", AdviceInput{Health: Health{PercentUsed: new(85), SmartPassed: new(true)}, Limits: Limits{Wear: 90}}, VerdictGood, "85% of its rated endurance is used."},
		{"wear 100", AdviceInput{Health: Health{PercentUsed: new(100), SmartPassed: new(true)}}, VerdictReplace, "used up its rated endurance"},
		{"spare low", AdviceInput{Health: Health{AvailableSpare: new(5), AvailableSpareThreshold: new(10), CriticalWarning: new(1), PercentUsed: new(60)}}, VerdictReplace, "5% left, limit 10%"},
		{"spare close", AdviceInput{Health: Health{AvailableSpare: new(15), AvailableSpareThreshold: new(10), CriticalWarning: new(0), PercentUsed: new(40)}}, VerdictWatch, "Only 15%"},
		{"spare full, threshold 99 (Apple)", AdviceInput{Health: Health{AvailableSpare: new(100), AvailableSpareThreshold: new(99), CriticalWarning: new(0), PercentUsed: new(1), SmartPassed: new(true)}, Kind: drive.KindSSD}, VerdictGood, ""},
		{"spare close, some used (Apple)", AdviceInput{Health: Health{AvailableSpare: new(99), AvailableSpareThreshold: new(99), CriticalWarning: new(0), PercentUsed: new(1)}}, VerdictWatch, "Only 99%"},
		{"read only", AdviceInput{Health: Health{CriticalWarning: new(NVMeWarnReadOnly), PercentUsed: new(40)}}, VerdictReplace, "read-only"},
		{"temperature bit", AdviceInput{Health: Health{CriticalWarning: new(NVMeWarnTemperature), Temperature: new(40), PercentUsed: new(1)}}, VerdictWatch, "too cold"},
		{"nvme limit", AdviceInput{Health: Health{Temperature: new(72), TempWarning: new(70), PercentUsed: new(1), SmartPassed: new(true)}}, VerdictWatch, "the drive's warning limit"},
		{"critical temp", AdviceInput{Health: Health{Temperature: new(85), TempWarning: new(70), TempCritical: new(80), PercentUsed: new(1)}}, VerdictWatch, "critical limit of 80"},
		{"user ssd limit", AdviceInput{Health: Health{Temperature: new(52), TempWarning: new(70), PercentUsed: new(1)}, Kind: drive.KindSSD, Limits: Limits{TempSSD: 50}}, VerdictWatch, "your limit for SSDs"},
		{"user hdd limit raised", AdviceInput{Health: hdd(func(h *Health) { h.Temperature = new(52) }), Kind: drive.KindHDD, Limits: Limits{TempHDD: 55}}, VerdictGood, ""},
		{"media errors", AdviceInput{Health: Health{MediaErrors: new(int64(3)), PercentUsed: new(1)}}, VerdictWatch, "3 media errors"},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := Judge(c.in)
			if v.Level != c.want {
				t.Errorf("level %q, want %q\n%s", v.Level, c.want, reasonText(v))
			}
			if c.contains != "" && !strings.Contains(reasonText(v), c.contains) {
				t.Errorf("reasons do not say %q:\n%s", c.contains, reasonText(v))
			}
			if v.Summary == "" {
				t.Error("no summary")
			}
		})
	}
}

func TestJudgeOrderAndStale(t *testing.T) {
	h := Health{
		Protocol: ProtocolATA, SmartPassed: new(false), Pending: new(int64(2)), CRCErrors: new(int64(1)),
		StaleAt: 1_700_000_000, NotWoken: true,
	}
	v := Judge(AdviceInput{Health: h, Kind: drive.KindHDD})
	if v.Level != VerdictReplace || v.StaleAt != h.StaleAt {
		t.Fatalf("verdict %+v", v)
	}
	levels := make([]VerdictLevel, 0, len(v.Reasons))
	for _, r := range v.Reasons {
		levels = append(levels, r.Level)
	}
	if !slices.IsSortedFunc(levels, func(a, b VerdictLevel) int { return verdictRank[a] - verdictRank[b] }) {
		t.Errorf("not most serious first: %v", levels)
	}
	if !strings.Contains(reasonText(v), "not woken up now") {
		t.Errorf("stale not told:\n%s", reasonText(v))
	}
}

func TestLimitsWearBands(t *testing.T) {
	for _, c := range []struct {
		wear int
		want []int
	}{
		{0, []int{80, 90, 100}},
		{80, []int{80, 90, 100}},
		{85, []int{85, 90, 100}},
		{50, []int{50, 60, 70, 80, 90, 100}},
		{100, []int{100}},
		{150, []int{80, 90, 100}},
	} {
		if got := (Limits{Wear: c.wear}).wearBands(); !slices.Equal(got, c.want) {
			t.Errorf("wear %d: %v, want %v", c.wear, got, c.want)
		}
	}
}
