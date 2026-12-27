package health

import (
	"fmt"
	"slices"
	"strings"

	"moraina/internal/diskmap"
	"moraina/internal/drive"
)

// Health advice uses the disk map's Advice type and levels, so that the
// views show both alike. The rules follow what drive makers and the
// smartmontools documentation say matters:
//   - The drive's own verdict (SMART overall health, NVMe critical
//     warnings) comes first: a drive that says it is failing is.
//   - Reallocated, pending and offline-uncorrectable sectors on ATA drives
//     are the best single predictors of failure (Backblaze's and Google's
//     fleet studies); any at all is worth a backup, more of them over time
//     is a drive on its way out.
//   - NVMe Percentage Used is the share of the rated endurance used; past
//     100 the drive keeps working but is out of its rating. Below the
//     spare threshold it will soon go read-only.
//   - Temperature: the drive's own warning threshold if it has one, else
//     60 °C for SSDs and 50 °C for hard disks, above which their makers'
//     operating ranges end or wear speeds up.

// Levels, as the disk map's advice.
const (
	LevelOK   = diskmap.LevelOK
	LevelInfo = diskmap.LevelInfo
	LevelWarn = diskmap.LevelWarn
)

// Temperature limits without a limit from the drive, °C.
const (
	tempSSD = 60
	tempHDD = 50
)

// Wear thresholds, percent of rated endurance.
const (
	wearHigh = 80
	wearOut  = 100
)

// AdviceInput is what the health advice depends on.
type AdviceInput struct {
	Health Health
	// Kind is the drive type package drive found.
	Kind drive.Kind
	OS   string // runtime.GOOS
	// Elevated: running as administrator (root).
	Elevated bool
	// Baseline is an older sample of the drive, nil if there is none: the
	// error counters are compared with it.
	Baseline *Sample
	// Summary is what the history says (rates, estimate), may be zero.
	Summary Summary
	// Limits are the user's thresholds; the zero value is the built-in
	// rules.
	Limits Limits
}

// Advise returns the recommendations about a drive's health, the most
// important first.
func Advise(in AdviceInput) []diskmap.Advice {
	h := &in.Health
	var all []diskmap.Advice
	all = append(all, verdictAdvice(h)...)
	if a := wearAdvice(h, in.Summary, in.Limits.wear()); a != nil {
		all = append(all, *a)
	}
	all = append(all, sectorAdvice(h, in.Baseline)...)
	if a := tempAdvice(h, in.Kind, in.Limits); a != nil {
		all = append(all, *a)
	}
	warned := slices.ContainsFunc(all, func(a diskmap.Advice) bool { return a.Level == LevelWarn })
	switch {
	case !h.HasData():
		all = append(all, unreadableAdvice(in))
	case !warned && h.SmartPassed != nil && *h.SmartPassed:
		all = append([]diskmap.Advice{{
			Level: LevelOK, Title: "The drive reports no problems",
			Text: "Its own health check passed" + countersNote(h) + ".",
		}}, all...)
	}
	if h.HasData() && !h.complete() && (h.Protocol == ProtocolATA || h.Protocol == ProtocolUnknown) && h.Smartctl == "" && len(h.Attributes) == 0 {
		all = append(all, smartctlHint(in.OS, "for the full SMART attributes"))
	}
	// Warnings first, then information, then what is fine.
	rank := map[string]int{LevelWarn: 0, LevelInfo: 1, LevelOK: 2}
	slices.SortStableFunc(all, func(a, b diskmap.Advice) int { return rank[a.Level] - rank[b.Level] })
	return all
}

// verdictAdvice is about what the drive says of itself: SMART failed, NVMe
// critical warnings, spare blocks.
func verdictAdvice(h *Health) []diskmap.Advice {
	var out []diskmap.Advice
	if h.SmartPassed != nil && !*h.SmartPassed {
		out = append(out, diskmap.Advice{
			Level: LevelWarn, Title: "The drive reports that it is failing",
			Text: "Its own health check (SMART) failed. Copy what you want to keep to another drive now, and replace this one.",
		})
	}
	// The temperature bit is told by the temperature advice.
	if cw := h.CriticalWarning; cw != nil && *cw&^NVMeWarnTemperature != 0 {
		out = append(out, diskmap.Advice{Level: LevelWarn, Title: "The drive raised a critical warning", Text: criticalWarningText(*cw &^ NVMeWarnTemperature)})
	}
	if s, t := h.AvailableSpare, h.AvailableSpareThreshold; s != nil && t != nil && *t > 0 && *s < *t {
		out = append(out, diskmap.Advice{
			Level: LevelWarn, Title: fmt.Sprintf("Spare blocks used up (%d%% left, limit %d%%)", *s, *t),
			Text: "The drive has almost no replacement blocks left and may soon switch to read-only. Back it up and plan to replace it.",
		})
	}
	return out
}

func wearAdvice(h *Health, sum Summary, high int) *diskmap.Advice {
	p := h.PercentUsed
	switch {
	case p == nil:
		return nil
	case *p >= wearOut:
		return &diskmap.Advice{
			Level: LevelWarn, Title: fmt.Sprintf("Rated endurance used up (%d%%)", *p),
			Text: "The drive has been written as much as its maker rates it for. Many keep working well past this, but keep backups current and watch the error counters.",
		}
	case *p >= high:
		return &diskmap.Advice{
			Level: LevelWarn, Title: fmt.Sprintf("%d%% of rated endurance used", *p),
			Text: "The drive is nearing the end of its rated life. Keep backups current and plan its replacement.",
		}
	}
	return &diskmap.Advice{Level: LevelOK, Title: fmt.Sprintf("%d%% of rated endurance used", *p), Text: wearText(sum)}
}

// sectorAdvice is about the error counters; ATA's sector counts are
// compared with the baseline to tell a drive getting worse.
func sectorAdvice(h *Health, baseline *Sample) []diskmap.Advice {
	var out []diskmap.Advice
	for _, c := range []struct {
		v    *int64
		base func(*Sample) *int64
		name string
		what string
	}{
		{h.Reallocated, func(s *Sample) *int64 { return s.Reallocated }, "reallocated sectors", "sectors the drive could not read reliably and replaced with spares"},
		{h.Pending, func(s *Sample) *int64 { return s.Pending }, "pending sectors", "sectors the drive could not read and will replace when next written"},
		{h.Uncorrectable, nil, "uncorrectable sectors", "sectors the drive's own scan could not read back"},
		{h.ReportedUncorrectable, nil, "reported uncorrectable errors", "reads the drive could not correct and reported as failed to the computer"},
	} {
		if c.v == nil || *c.v <= 0 {
			continue
		}
		grew := ""
		if baseline != nil && c.base != nil {
			if b := c.base(baseline); b != nil && *c.v > *b {
				grew = fmt.Sprintf(" The number grew from %d, so the drive is getting worse: replace it soon.", *b)
			}
		}
		out = append(out, diskmap.Advice{
			Level: LevelWarn, Title: fmt.Sprintf("%d %s", *c.v, c.name),
			Text: "These are " + c.what + ". They often come before a failure: make sure your backups are current." + grew,
		})
	}
	if e := h.MediaErrors; e != nil && *e > 0 {
		out = append(out, diskmap.Advice{
			Level: LevelWarn, Title: fmt.Sprintf("%d media errors", *e),
			Text: "The drive found data it could not read back correctly. Make sure your backups are current.",
		})
	}
	if c := h.CRCErrors; c != nil && *c > 0 {
		out = append(out, diskmap.Advice{
			Level: LevelInfo, Title: fmt.Sprintf("%d interface (CRC) errors", *c),
			Text: "Data was garbled on its way through the cable or connector, not on the disk. If the number keeps growing, reseat or replace the SATA cable.",
		})
	}
	return out
}

func criticalWarningText(cw int) string {
	var parts []string
	if cw&NVMeWarnSpare != 0 {
		parts = append(parts, "the spare blocks are below their threshold")
	}
	if cw&NVMeWarnTemperature != 0 {
		parts = append(parts, "the temperature is outside its limits")
	}
	if cw&NVMeWarnReliability != 0 {
		parts = append(parts, "its reliability is degraded by media or internal errors")
	}
	if cw&NVMeWarnReadOnly != 0 {
		parts = append(parts, "it has switched to read-only")
	}
	if cw&NVMeWarnBackup != 0 {
		parts = append(parts, "its power-loss protection failed")
	}
	if cw&NVMeWarnPMR != 0 {
		parts = append(parts, "its persistent memory region is unreliable")
	}
	if len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("warning bits 0x%02x are set", cw))
	}
	return "The drive says " + strings.Join(parts, ", ") + ". Back up what is on it."
}

func wearText(s Summary) string {
	switch {
	case s.DaysLeft != nil && *s.DaysLeft > 0:
		years := float64(*s.DaysLeft) / 365
		if years >= 20 {
			return "At the rate it has been used, it will outlast its other parts by far."
		}
		return fmt.Sprintf("At the rate it has been used, it reaches its rating in about %s.", humanDays(*s.DaysLeft))
	default:
		return "Well within its rating."
	}
}

func humanDays(d int) string {
	switch {
	case d >= 730:
		return fmt.Sprintf("%d years", d/365)
	case d >= 60:
		return fmt.Sprintf("%d months", d/30)
	}
	return fmt.Sprintf("%d days", d)
}

func countersNote(h *Health) string {
	switch h.Protocol {
	case ProtocolATA:
		if h.Reallocated != nil || h.Pending != nil {
			return " and it has no bad sectors"
		}
	case ProtocolNVMe:
		if h.MediaErrors != nil {
			return " and it has no media errors"
		}
	case ProtocolSCSI, ProtocolUnknown:
	}
	return ""
}

func tempAdvice(h *Health, kind drive.Kind, lim Limits) *diskmap.Advice {
	bit := h.CriticalWarning != nil && *h.CriticalWarning&NVMeWarnTemperature != 0
	if h.Temperature == nil {
		if bit {
			return &diskmap.Advice{Level: LevelWarn, Title: "Outside its temperature limits", Text: "The drive reports a temperature outside its limits. Check the airflow around it."}
		}
		return nil
	}
	t := *h.Temperature
	limit, from := tempLimit(h, kind, lim)
	if t < limit && bit {
		// Its own limits say so (too cold, or a sensor other than the
		// composite temperature).
		return &diskmap.Advice{
			Level: LevelWarn, Title: fmt.Sprintf("Outside its temperature limits (%d °C)", t),
			Text: "The drive reports a temperature outside its limits, on one of its sensors or too cold. Check the airflow around it.",
		}
	}
	if t < limit {
		return nil
	}
	a := diskmap.Advice{
		Level: LevelWarn, Title: fmt.Sprintf("Running hot: %d °C", t),
		Text: fmt.Sprintf("That is at or above %d °C (%s). Heat shortens a drive's life and makes SSDs slow down; check the airflow around it, and give an M.2 drive a heatsink.", limit, from),
	}
	if h.TempCritical != nil && t >= *h.TempCritical {
		a.Text = fmt.Sprintf("That is at or above its critical limit of %d °C: it may throttle hard or shut down. Improve the cooling now.", *h.TempCritical)
	}
	return &a
}

// unreadableAdvice explains why nothing could be read, and what would help.
func unreadableAdvice(in AdviceInput) diskmap.Advice {
	h := in.Health
	if a, ok := coverageAdvice(in); ok {
		return a
	}
	switch {
	case h.Virtual:
		return diskmap.Advice{
			Level: LevelOK, Title: "Virtual disk",
			Text: "This disk is virtual (a virtual machine's, WSL's, Storage Spaces or a disk image): it has no health data of its own. Check the physical drives behind it on the host.",
		}
	case h.Asleep:
		return diskmap.Advice{
			Level: LevelInfo, Title: "The disk is asleep",
			Text: "It was left in standby rather than woken up just to read its health. Look again while it is in use.",
		}
	case h.NotWoken && in.OS == "windows" && !in.Elevated:
		return diskmap.Advice{
			Level: LevelInfo, Title: "Not read, to keep the disk asleep",
			Text: "Without administrator rights Windows cannot tell whether a hard disk that stopped on its own timer is in standby, and reading its health could spin it up. It is read while it is in use (look again then), or at any time as administrator.",
		}
	case h.NotWoken:
		return diskmap.Advice{
			Level: LevelInfo, Title: "Not read, to keep the disk asleep",
			Text: "The disk (or its USB bridge or controller) does not tell whether it is in standby, and reading its health could spin it up. It is read while it is in use: look again then.",
		}
	case h.Smartctl == "" && h.SmartctlRefused != "":
		return refusedSmartctlAdvice(in.OS, h.SmartctlRefused)
	case h.Smartctl == "" && h.NeedsAdmin && !in.Elevated:
		hint := smartctlHint(in.OS, "as well: it reads drives the system cannot, such as those behind RAID controllers and USB bridges")
		hint.Title = "Needs administrator rights"
		hint.Text = "The system shares this drive's health data only with administrators (root): run Moraina as administrator to read it. " + hint.Text
		return hint
	case h.Smartctl == "":
		hint := smartctlHint(in.OS, "to read its health")
		hint.Title = "Health data not readable"
		return hint
	case h.NeedsAdmin && !in.Elevated:
		a := diskmap.Advice{
			Level: LevelInfo, Title: "Needs administrator rights",
			Text: "smartctl is installed, but the system lets only administrators read the drive's health data. Run Moraina as administrator (root) to see it.",
		}
		if in.OS != "windows" {
			a.Command = "sudo smartctl -a " + SmartctlDevice(in.OS, h.Device)
			a.Admin = true
		}
		return a
	}
	return diskmap.Advice{
		Level: LevelInfo, Title: "Health data not available",
		Text: "Neither the system nor smartctl could read this drive's health data. USB enclosures, RAID controllers and virtual disks often hide it.",
	}
}

// smartctlHint suggests installing smartmontools.
// refusedSmartctlAdvice explains why the smartctl at path was not used as
// root (see FindSmartctl) and what to do instead.
func refusedSmartctlAdvice(goos, path string) diskmap.Advice {
	a := diskmap.Advice{
		Level: LevelInfo, Title: "smartctl not used as root",
		Text: "smartctl is installed at " + path + ", but Moraina runs as root and does not run it from there: a user account can change that folder, so another program could swap it to run with root rights. Run Moraina without root (smartctl then reads what it can), or install smartmontools to a folder only root can change",
	}
	if goos == "darwin" {
		a.Text += ", with MacPorts (/opt/local/sbin):"
		a.Command = "sudo port install smartmontools"
		a.Admin = true
	} else {
		a.Text += ", with the system's package manager (/usr/sbin)."
	}
	return a
}

func smartctlHint(goos, purpose string) diskmap.Advice {
	a := diskmap.Advice{Level: LevelInfo, Title: "Install smartmontools"}
	switch goos {
	case "windows":
		a.Text = "Install smartmontools " + purpose + " (Moraina uses its smartctl when it is there; it then needs Moraina to run as administrator for most drives):"
		a.Command = "winget install smartmontools.smartmontools"
	case "darwin":
		a.Text = "macOS itself shares only the drive's overall SMART verdict; the full health data takes a tool such as smartctl. Install smartmontools " + purpose + " with Homebrew (or with MacPorts: sudo port install smartmontools):"
		a.Command = "brew install smartmontools"
	case "linux":
		a.Text = "Install smartmontools " + purpose + " (on Fedora: sudo dnf install smartmontools); reading most drives then needs Moraina to run as root:"
		a.Command = "sudo apt install smartmontools"
		a.Admin = true
	default:
		a.Text = "Install smartmontools " + purpose + "."
	}
	return a
}
