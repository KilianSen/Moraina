package health

import (
	"cmp"
	"fmt"
	"slices"

	"moraina/internal/drive"
)

// The verdict is the one-word answer to "how is this drive doing?": good,
// watch, replace soon, or unknown, with the reasons in plain language. It
// is computed here, from the same readings and rules as the advice, so
// that every view and the alerts agree. It is deliberately conservative:
//   - Replace soon: the drive says it is failing (SMART failed, NVMe
//     critical warnings other than the temperature, spare blocks below
//     their threshold, read-only), a pre-failure attribute at or below its
//     threshold, bad sectors that grew within the last 30 days or are many
//     (manyReallocated, manyPending), or the rated endurance used up.
//   - Watch: any reallocated, pending or uncorrectable sector, reported
//     uncorrectable errors or media errors; wear at or above the user's
//     limit (80% by default); spare blocks close to their threshold; an
//     age or usage attribute at its threshold; running hot.
//   - Good: none of that, and the drive told enough to judge: its overall
//     verdict, its NVMe critical warnings, error counters, wear or the
//     attribute table. A drive that told only its temperature is unknown.
//   - Unknown: nothing beyond the identity was read (asleep, not woken,
//     virtual, needs administrator rights, hidden by a USB bridge).
//
// Figures carried over from the last reading (Health.StaleAt) are judged
// as they were, and the verdict says so.

// VerdictLevel is a drive's verdict.
type VerdictLevel string

// The verdicts, and the level of a reason that is only information.
const (
	VerdictGood    VerdictLevel = "good"
	VerdictWatch   VerdictLevel = "watch"
	VerdictReplace VerdictLevel = "replace"
	VerdictUnknown VerdictLevel = "unknown"
	ReasonInfo     VerdictLevel = "info"
)

// Many bad sectors: from these counts a drive is to be replaced even if
// the count did not grow lately.
const (
	manyReallocated = 100
	manyPending     = 10
)

// spareMargin: spare blocks within this many points above their threshold
// are worth watching, once some are used: Apple SSDs report a threshold of
// 99%, so a full 100% is not close to running out.
const spareMargin = 10

// Reason is one finding behind a verdict.
type Reason struct {
	// Level is what the finding alone would make the verdict: replace,
	// watch, or info for what is fine or only worth knowing.
	Level VerdictLevel `json:"level"`
	Text  string       `json:"text"`
}

// Verdict is the overall health of a drive.
type Verdict struct {
	Level VerdictLevel `json:"level"`
	// Summary says in a sentence what to do.
	Summary string `json:"summary"`
	// Reasons are the findings, the most serious first.
	Reasons []Reason `json:"reasons"`
	// StaleAt is set (Unix seconds) when the verdict is of figures carried
	// over from an earlier reading (Health.StaleAt).
	StaleAt int64 `json:"staleAt"`
}

var verdictSummary = map[VerdictLevel]string{
	VerdictGood:    "No signs of trouble.",
	VerdictWatch:   "Keep an eye on it and keep your backups current.",
	VerdictReplace: "Back up what is on it now and plan to replace it.",
	VerdictUnknown: "Not enough data to judge.",
}

var verdictRank = map[VerdictLevel]int{VerdictReplace: 0, VerdictWatch: 1, ReasonInfo: 2}

// Judge returns the verdict about a drive. It uses in.Health, in.Kind,
// in.Elevated, in.Baseline (for bad sectors that grew) and in.Limits.
func Judge(in AdviceInput) Verdict {
	h := &in.Health
	v := Verdict{StaleAt: h.StaleAt}
	if h.StaleAt != 0 {
		text := "The drive did not answer now: this is from its last reading that worked."
		if h.Asleep || h.NotWoken {
			text = "The disk was not woken up now: this is from its last reading."
		}
		v.Reasons = append(v.Reasons, Reason{ReasonInfo, text})
	}
	if !h.HasData() {
		v.Level = VerdictUnknown
		v.Reasons = append(v.Reasons, Reason{ReasonInfo, unreadableReason(h, in.Elevated)})
		v.Summary = verdictSummary[v.Level]
		return v
	}
	add := func(level VerdictLevel, format string, args ...any) {
		v.Reasons = append(v.Reasons, Reason{level, fmt.Sprintf(format, args...)})
	}
	selfReasons(h, add)
	sectorReasons(h, in.Baseline, add)
	attributeReasons(h, add)
	wearReasons(h, in.Limits.wear(), add)
	tempReasons(h, in.Kind, in.Limits, add)

	v.Level = VerdictGood
	for _, r := range v.Reasons {
		switch {
		case r.Level == VerdictReplace:
			v.Level = VerdictReplace
		case r.Level == VerdictWatch && v.Level == VerdictGood:
			v.Level = VerdictWatch
		}
	}
	if v.Level == VerdictGood {
		if !judgeable(h) {
			v.Level = VerdictUnknown
			add(ReasonInfo, "Only the temperature or the power-on time could be read, not the drive's error counters or its own health check.")
		} else if h.SmartPassed != nil && *h.SmartPassed {
			add(ReasonInfo, "The drive's own health check passed%s.", countersNote(h))
		}
	}
	slices.SortStableFunc(v.Reasons, func(a, b Reason) int { return cmp.Compare(verdictRank[a.Level], verdictRank[b.Level]) })
	v.Summary = verdictSummary[v.Level]
	return v
}

// judgeable reports whether the drive told enough for a "good": its
// overall verdict, its critical warnings, error counters, wear or the
// attribute table.
func judgeable(h *Health) bool {
	return h.SmartPassed != nil || h.CriticalWarning != nil || h.Reallocated != nil || h.Pending != nil ||
		h.MediaErrors != nil || h.PercentUsed != nil || len(h.Attributes) > 0
}

// unreadableReason says why nothing could be read.
func unreadableReason(h *Health, elevated bool) string {
	switch {
	case h.Virtual:
		return "This is a virtual disk: it has no health data of its own. Check the physical drives behind it."
	case h.Asleep:
		return "The disk was asleep and was left asleep rather than woken up to read it. Look again while it is in use."
	case h.NotWoken:
		return "Not read, so as not to wake the disk up: it is read while it is in use, or at any time as administrator."
	case h.NeedsAdmin && !elevated:
		return "The system shares this drive's health data only with administrators."
	}
	return "Neither the system nor smartctl could read this drive's health data; USB enclosures and RAID controllers often hide it."
}

type addFunc func(level VerdictLevel, format string, args ...any)

// selfReasons are about what the drive says of itself.
func selfReasons(h *Health, add addFunc) {
	if h.SmartPassed != nil && !*h.SmartPassed {
		add(VerdictReplace, "The drive's own health check (SMART) failed: copy what you want to keep to another drive now.")
	}
	cw := 0
	if h.CriticalWarning != nil {
		cw = *h.CriticalWarning
	}
	s, t := h.AvailableSpare, h.AvailableSpareThreshold
	switch {
	case s != nil && t != nil && *t > 0 && *s < *t:
		add(VerdictReplace, "Its spare blocks are used up (%d%% left, limit %d%%): it may soon switch to read-only.", *s, *t)
	case cw&NVMeWarnSpare != 0:
		add(VerdictReplace, "The drive reports that its spare blocks are below their limit: it may soon switch to read-only.")
	case s != nil && t != nil && *t > 0 && *s < *t+spareMargin && *s < 100:
		add(VerdictWatch, "Only %d%% of its spare blocks are left; below %d%% it may switch to read-only.", *s, *t)
	}
	if cw&NVMeWarnReliability != 0 {
		add(VerdictReplace, "The drive reports that its reliability is degraded by media or internal errors.")
	}
	if cw&NVMeWarnReadOnly != 0 {
		add(VerdictReplace, "The drive has switched to read-only: copy your data off it.")
	}
	if cw&NVMeWarnBackup != 0 {
		add(VerdictReplace, "Its power-loss protection has failed: data being written when the power goes may be lost.")
	}
	if cw&NVMeWarnPMR != 0 {
		add(VerdictReplace, "Its persistent memory region has become unreliable.")
	}
}

// sectorReasons are about the error counters; reallocated and pending
// sectors that grew since the baseline (the oldest sample of the last 30
// days) mean a drive getting worse.
func sectorReasons(h *Health, baseline *Sample, add addFunc) {
	grew := func(v *int64, base func(*Sample) *int64) (int64, bool) {
		if baseline == nil {
			return 0, false
		}
		b := base(baseline)
		return deref(b), b != nil && *v > *b
	}
	if p := h.Pending; p != nil && *p > 0 {
		level, extra := VerdictWatch, ""
		if b, ok := grew(p, func(s *Sample) *int64 { return s.Pending }); ok {
			level, extra = VerdictReplace, fmt.Sprintf(" Up from %d within the last month: it is getting worse.", b)
		} else if *p >= manyPending {
			level = VerdictReplace
		}
		add(level, "%s could not be read and %s waiting to be remapped: back up this drive.%s", sectors(*p), isAre(*p), extra)
	}
	if r := h.Reallocated; r != nil && *r > 0 {
		level, extra := VerdictWatch, ""
		if b, ok := grew(r, func(s *Sample) *int64 { return s.Reallocated }); ok {
			level, extra = VerdictReplace, fmt.Sprintf(" Up from %d within the last month: it is getting worse.", b)
		} else if *r >= manyReallocated {
			level = VerdictReplace
		}
		add(level, "%s went bad and %s replaced with spares. Bad sectors often come before a failure.%s", sectors(*r), wasWere(*r), extra)
	}
	if u := h.Uncorrectable; u != nil && *u > 0 {
		level := VerdictWatch
		if *u >= manyPending {
			level = VerdictReplace
		}
		add(level, "The drive's own surface scan could not read back %s.", sectors(*u))
	}
	if u := h.ReportedUncorrectable; u != nil && *u > 0 {
		add(VerdictWatch, "%s could not be corrected and failed: data on the drive may already be damaged.", plural(*u, "read", "reads"))
	}
	if e := h.MediaErrors; e != nil && *e > 0 {
		add(VerdictWatch, "The drive found data it could not read back correctly (%s).", plural(*e, "media error", "media errors"))
	}
	if c := h.CRCErrors; c != nil && *c > 0 {
		add(ReasonInfo, "%s in the cable or connector, not on the disk itself. If the number keeps growing, reseat or replace the cable.", plural(*c, "transfer error", "transfer errors"))
	}
}

// attributeReasons are about ATA attributes at or below their threshold
// that the summary fields above do not cover.
func attributeReasons(h *Health, add addFunc) {
	for _, a := range h.Attributes {
		if !a.Failing {
			continue
		}
		name := a.Name
		if name == "" {
			name = "unknown"
		}
		if prefailure(a.ID) {
			add(VerdictReplace, "SMART attribute %d (%s) is at or below the limit its maker set for a failing drive.", a.ID, name)
		} else {
			add(VerdictWatch, "SMART attribute %d (%s) is at or below its limit: a sign of age or heavy use rather than of a failure.", a.ID, name)
		}
	}
}

func wearReasons(h *Health, high int, add addFunc) {
	p := h.PercentUsed
	switch {
	case p == nil:
	case *p >= wearOut:
		add(VerdictReplace, "It has used up its rated endurance (%d%%). Many drives keep working past this, but it is beyond what its maker rates it for.", *p)
	case *p >= high:
		add(VerdictWatch, "%d%% of its rated endurance is used: plan its replacement.", *p)
	default:
		add(ReasonInfo, "%d%% of its rated endurance is used.", *p)
	}
}

func tempReasons(h *Health, kind drive.Kind, lim Limits, add addFunc) {
	bit := h.CriticalWarning != nil && *h.CriticalWarning&NVMeWarnTemperature != 0
	if h.Temperature == nil {
		if bit {
			add(VerdictWatch, "The drive reports a temperature outside its limits: check the airflow around it.")
		}
		return
	}
	t := *h.Temperature
	limit, from := tempLimit(h, kind, lim)
	switch {
	case h.TempCritical != nil && *h.TempCritical > 0 && t >= *h.TempCritical:
		add(VerdictWatch, "It is at %d °C, at or above its critical limit of %d °C: it may slow down hard or shut off. Improve the cooling.", t, *h.TempCritical)
	case t >= limit:
		add(VerdictWatch, "It runs hot: %d °C, at or above %d °C (%s). Heat shortens a drive's life.", t, limit, from)
	case bit:
		add(VerdictWatch, "The drive reports a temperature outside its limits, on one of its sensors or too cold.")
	}
}

func sectors(n int64) string { return plural(n, "sector", "sectors") }

func plural(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func isAre(n int64) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func wasWere(n int64) string {
	if n == 1 {
		return "was"
	}
	return "were"
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// verdictName is how a verdict reads in a sentence.
var verdictName = map[VerdictLevel]string{
	VerdictGood:    "good",
	VerdictWatch:   "worth watching",
	VerdictReplace: "replace soon",
	VerdictUnknown: "unknown",
}
