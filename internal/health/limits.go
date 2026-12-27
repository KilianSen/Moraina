package health

import "moraina/internal/drive"

// Limits are the thresholds the user can set for the health verdict, the
// advice and the alerts (Settings › Integration). The zero value of each
// number means "automatic": the built-in rule applies.
type Limits struct {
	// TempHDD and TempSSD are the temperatures, in °C, from which a hard
	// disk or an SSD counts as running hot; 0 uses the drive's own warning
	// limit, else 50 °C for hard disks and 60 °C for SSDs.
	TempHDD int
	TempSSD int
	// Wear is the share of the rated endurance used, in percent, from
	// which a drive is to be watched and an alert is raised (then again at
	// every further 10%, and at 100%); 0 means wearHigh (80%).
	Wear int
	// NewSectors alerts about every new reallocated, pending or
	// uncorrectable sector and media error.
	NewSectors bool
	// VerdictChange alerts when a drive's verdict changes (good, watch,
	// replace soon).
	VerdictChange bool
}

// DefaultLimits are the limits of a fresh install: the built-in
// temperature rules, wear from 80%, alerts about new bad sectors.
func DefaultLimits() Limits {
	return Limits{Wear: wearHigh, NewSectors: true}
}

// wear returns the wear threshold, wearHigh if unset.
func (l Limits) wear() int {
	if l.Wear <= 0 || l.Wear > wearOut {
		return wearHigh
	}
	return l.Wear
}

// wearBands are the levels of wear alerted about as they are crossed: the
// threshold, every further 10%, and 100% (80, 90, 100 by default).
func (l Limits) wearBands() []int {
	w := l.wear()
	out := []int{w}
	for b := (w/10 + 1) * 10; b <= wearOut; b += 10 {
		out = append(out, b)
	}
	if out[len(out)-1] != wearOut {
		out = append(out, wearOut)
	}
	return out
}

// tempLimit returns the temperature from which the drive counts as hot,
// and where that limit comes from: the user's setting for its kind, the
// drive's own warning limit, or the default for its kind. A drive of
// unknown kind (a disk behind a USB bridge, often a hard disk) is held to
// the stricter hard disk rules.
func tempLimit(h *Health, kind drive.Kind, l Limits) (limit int, from string) {
	ssd := kind == drive.KindSSD
	switch {
	case !ssd && l.TempHDD > 0:
		return l.TempHDD, "your limit for hard disks"
	case ssd && l.TempSSD > 0:
		return l.TempSSD, "your limit for SSDs"
	case h.TempWarning != nil && *h.TempWarning > 0:
		return *h.TempWarning, "the drive's warning limit"
	case ssd:
		return tempSSD, "SSDs"
	}
	return tempHDD, "hard disks"
}

// userTempLimit returns the user's temperature limit for the kind (that
// for hard disks if it is not known), 0 if it is automatic.
func userTempLimit(kind drive.Kind, l Limits) int {
	if kind == drive.KindSSD {
		return l.TempSSD
	}
	return l.TempHDD
}
