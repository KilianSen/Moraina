// Package settings holds the user's preferences: what a scan reads, how
// sizes are shown, which cleanup rules apply, how careful file actions are.
// They are stored as versioned JSON in the config folder (settings.json,
// beside window.json), written atomically, and read leniently: a value
// that is missing, of the wrong type or out of range falls back to its
// default, and keys this version does not know are kept in the file.
package settings

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// CurrentVersion is the version of the settings format this build writes.
// Bump it when a setting changes meaning, and convert older files in
// migrate.
const CurrentVersion = 1

// Settings is everything the user can set. Sections that later versions
// add go next to the others; until then their keys are kept in the file
// untouched.
type Settings struct {
	// Version is the format version; see CurrentVersion.
	Version     int         `json:"version"`
	Scan        Scan        `json:"scan"`
	Display     Display     `json:"display"`
	Cleanup     Cleanup     `json:"cleanup"`
	FileActions FileActions `json:"fileActions"`
	Elevation   Elevation   `json:"elevation"`
	Snapshots   Snapshots   `json:"snapshots"`
	Treemap     Treemap     `json:"treemap"`
	Integration Integration `json:"integration"`
	Duplicates  Duplicates  `json:"duplicates"`
	Updates     Updates     `json:"updates"`
}

// Scan settings apply to the next scan started.
type Scan struct {
	// Exclude lists what a scan skips: name patterns matched against each
	// file and folder name ("node_modules", "*.tmp"; * and ? are wildcards)
	// and absolute paths, which skip that file or folder and everything in
	// it.
	Exclude []string `json:"exclude"`
	// CrossFilesystems descends into other drives and mounts below the
	// scanned folder; off, a scan stays on the drive it started on.
	CrossFilesystems bool `json:"crossFilesystems"`
	// FollowLinks descends into symbolic links and junctions that point to
	// folders outside the scanned folder, each target once, never in a loop.
	FollowLinks bool `json:"followLinks"`
	// SkipCloud leaves folders whose contents are only in the cloud
	// (OneDrive and similar placeholders) unread; reading them would
	// download their listing.
	SkipCloud bool `json:"skipCloud"`
	// Workers is how many folders are read in parallel; 0 picks a number
	// from the CPU count.
	Workers int `json:"workers"`
	// ReopenLast scans LastPath at startup when no folder was given on the
	// command line.
	ReopenLast bool `json:"reopenLast"`
	// LastPath is the folder scanned last. The app keeps it up to date;
	// SetSettings ignores it.
	LastPath string `json:"lastPath"`
	// Live keeps a finished scan up to date while files change on disk,
	// without scanning again. Unlike the others it applies at once.
	Live bool `json:"live"`
}

// Theme is the color theme.
type Theme string

// The themes.
const (
	ThemeSystem Theme = "system"
	ThemeLight  Theme = "light"
	ThemeDark   Theme = "dark"
)

// SizeMode is the size the views measure by default.
type SizeMode string

// The size modes.
const (
	SizeLogical SizeMode = "size"
	SizeOnDisk  SizeMode = "alloc"
)

// Units chooses how byte counts are shown.
type Units string

// The unit systems.
const (
	// UnitsBinary: powers of 1024, KiB, MiB, GiB.
	UnitsBinary Units = "binary"
	// UnitsDecimal: powers of 1000, kB, MB, GB.
	UnitsDecimal Units = "decimal"
)

// Density is how tightly lists are packed.
type Density string

// The densities.
const (
	DensityComfortable Density = "comfortable"
	DensityCompact     Density = "compact"
)

// Display settings.
type Display struct {
	Theme Theme `json:"theme"`
	// SizeMode is the size shown when the app starts; the toolbar switch
	// changes it.
	SizeMode SizeMode `json:"sizeMode"`
	Units    Units    `json:"units"`
	// ShowHidden lists hidden and system files. Either way they count in
	// their folders' totals.
	ShowHidden bool    `json:"showHidden"`
	Density    Density `json:"density"`
	// Columns lists the optional tree columns shown, in TreeColumns
	// order: none by default.
	Columns []string `json:"columns"`
}

// TreeColumns are the optional columns of the tree, in the order shown:
// the number of folders, the average file size, the space saved on disk,
// the attributes and the owner.
var TreeColumns = []string{"folders", "avgSize", "saved", "attributes", "owner"}

// Cleanup settings.
type Cleanup struct {
	// DisabledRules lists the IDs of rules that are not applied.
	DisabledRules []string `json:"disabledRules"`
	// StaleMonths is how long a match must be untouched to count as stale.
	StaleMonths int `json:"staleMonths"`
	// Ignored lists matches, by absolute path, the Cleanup tab no longer
	// shows.
	Ignored []string `json:"ignored"`
}

// FileActions settings.
type FileActions struct {
	// ConfirmSingleFile asks before moving a single file to the trash.
	// Folders and several items are always confirmed.
	ConfirmSingleFile bool `json:"confirmSingleFile"`
	// Protected lists absolute paths that are never moved to the trash,
	// nor is anything that contains them.
	Protected []string `json:"protected"`
}

// ElevationOffer says whether Moraina offers to rescan as administrator.
type ElevationOffer string

// The elevation choices.
const (
	// ElevationAsk offers "Rescan as administrator" when folders were denied.
	ElevationAsk ElevationOffer = "ask"
	// ElevationNever never offers it.
	ElevationNever ElevationOffer = "never"
)

// Elevation settings.
type Elevation struct {
	Offer ElevationOffer `json:"offer"`
}

// Snapshots settings: saved scans.
type Snapshots struct {
	// Autosave saves every scan that finishes (not stopped ones, not
	// opened ones) to the config folder, for Recent scans and comparing.
	Autosave bool `json:"autosave"`
	// AutosaveKeep is how many autosaved scans are kept per folder.
	AutosaveKeep int `json:"autosaveKeep"`
	// RestoreTabs reopens the tabs of the last session at startup, from
	// their saved scans (autosaves), without scanning again.
	RestoreTabs bool `json:"restoreTabs"`
}

// TreemapColoring is what the treemap's colors show.
type TreemapColoring string

// The treemap colorings.
const (
	// ColorByFolder gives each subfolder its own hue.
	ColorByFolder TreemapColoring = "folder"
	// ColorByType colors files by kind (video, image, archive, …).
	ColorByType TreemapColoring = "type"
	// ColorByAge colors by modification time, from new to old.
	ColorByAge TreemapColoring = "age"
)

// Treemap settings.
type Treemap struct {
	// Coloring is what the colors show; the chooser under the treemap
	// changes it. While scans are compared the map shows growth instead.
	Coloring TreemapColoring `json:"coloring"`
}

// Integration settings: the tray icon, disk history and low-space alerts.
// Starting with the system and the context menu entry are not settings:
// the OS registration itself is the truth (see internal/integrate).
type Integration struct {
	// Tray shows an icon in the notification area (menu bar on macOS)
	// with the drives and their free space.
	Tray bool `json:"tray"`
	// CloseToTray keeps Moraina running in the tray when its window is
	// closed. Only with Tray.
	CloseToTray bool `json:"closeToTray"`
	// HistoryMinutes is how often the free space of every drive is
	// recorded while Moraina runs: 0 (off), 15 or 60.
	HistoryMinutes int `json:"historyMinutes"`
	// Alerts shows a notification when a drive runs low on space.
	Alerts bool `json:"alerts"`
	// AlertPercent and AlertGB: a drive is low when its free space is
	// below AlertPercent of its size and below AlertGB gigabytes (0: no
	// such limit), that is, below the smaller of the two.
	AlertPercent int `json:"alertPercent"`
	AlertGB      int `json:"alertGB"`
	// Drives overrides the threshold of single drives.
	Drives []DriveAlert `json:"drives"`
	// HealthAlerts shows a notification when a drive's health gets worse:
	// it reports failing, its spare blocks run out, more bad sectors, wear
	// crossing 80, 90 or 100% of its rating. Each change is told once.
	HealthAlerts bool `json:"healthAlerts"`
	// Health holds the limits of the drive health verdict and its alerts.
	Health HealthLimits `json:"health"`
}

// HealthLimits are the thresholds of the drive health verdict, its advice
// and its alerts. A temperature of 0 is automatic: the drive's own warning
// limit, else 50 °C for hard disks and 60 °C for SSDs.
type HealthLimits struct {
	// TempHDD and TempSSD are the temperatures, in °C, from which a hard
	// disk or an SSD counts as running hot; 0 for automatic.
	TempHDD int `json:"tempHDD"`
	TempSSD int `json:"tempSSD"`
	// WearPercent is the share of the rated endurance used from which an
	// SSD is to be watched, and alerted about (then at every further 10%).
	WearPercent int `json:"wearPercent"`
	// NewSectors alerts about every new bad (reallocated, pending,
	// uncorrectable) sector and media error.
	NewSectors bool `json:"newSectors"`
	// VerdictChange alerts when a drive's verdict changes.
	VerdictChange bool `json:"verdictChange"`
}

// DriveAlert is the low-space threshold of one drive.
type DriveAlert struct {
	// Path is the drive or mount point as listed (C:\ or /home).
	Path    string `json:"path"`
	Off     bool   `json:"off"`
	Percent int    `json:"percent"`
	GB      int    `json:"gb"`
}

// HistoryIntervals are the sampling intervals offered, in minutes.
var HistoryIntervals = []int{0, 15, 60}

// Duplicates settings: finding files with the same contents.
type Duplicates struct {
	// MinSize is the smallest file compared, in bytes; the Duplicates tab
	// starts with it.
	MinSize int64 `json:"minSize"`
}

// UpdateMode is what Moraina does about new releases.
type UpdateMode string

// The update modes.
const (
	// UpdatesAuto downloads a new release in the background; it is
	// installed when Moraina restarts (or at once with "Restart now").
	UpdatesAuto UpdateMode = "auto"
	// UpdatesNotify only says that a new release is out.
	UpdatesNotify UpdateMode = "notify"
	// UpdatesOff never checks on its own ("Check now" still does).
	UpdatesOff UpdateMode = "off"
)

// Updates settings. When GitHub was last asked and the version the user
// skipped are kept by the updater, not here.
type Updates struct {
	Mode UpdateMode `json:"mode"`
}

// Limits on what is kept.
const (
	MaxWorkers     = 64
	MaxStaleMonths = 120
	maxListLen     = 500
	maxEntryLen    = 4096
	defaultStale   = 6
	// MaxAutosaveKeep caps Snapshots.AutosaveKeep.
	MaxAutosaveKeep = 1000
	defaultKeep     = 10
	// MaxAlertPercent and MaxAlertGB cap the low-space thresholds.
	MaxAlertPercent = 90
	MaxAlertGB      = 100000
	defaultAlertPct = 10
	defaultAlertGB  = 10
	maxDrives       = 64
	// MinHealthTemp and MaxHealthTemp bound the health temperature limits
	// (0, automatic, aside); DefaultHealthWear is the wear limit of a fresh
	// install, MinHealthWear the lowest one.
	MinHealthTemp     = 30
	MaxHealthTemp     = 90
	DefaultHealthWear = 80
	MinHealthWear     = 10
	// DefaultDupMinSize and MaxDupMinSize bound Duplicates.MinSize.
	DefaultDupMinSize = 1 << 20
	MaxDupMinSize     = 1 << 40
)

// Defaults returns the settings of a fresh install.
func Defaults() Settings {
	return Settings{
		Version: CurrentVersion,
		Scan: Scan{
			Exclude:   []string{},
			SkipCloud: true,
			Live:      true,
		},
		Display: Display{
			Theme:      ThemeSystem,
			SizeMode:   SizeLogical,
			Units:      UnitsBinary,
			ShowHidden: true,
			Density:    DensityComfortable,
			Columns:    []string{},
		},
		Cleanup: Cleanup{
			DisabledRules: []string{},
			StaleMonths:   defaultStale,
			Ignored:       []string{},
		},
		FileActions: FileActions{
			ConfirmSingleFile: true,
			Protected:         []string{},
		},
		Elevation: Elevation{Offer: ElevationAsk},
		Snapshots: Snapshots{Autosave: true, AutosaveKeep: defaultKeep},
		Treemap:   Treemap{Coloring: ColorByFolder},
		Integration: Integration{
			AlertPercent: defaultAlertPct,
			AlertGB:      defaultAlertGB,
			Drives:       []DriveAlert{},
			Health:       HealthLimits{WearPercent: DefaultHealthWear, NewSectors: true},
		},
		Duplicates: Duplicates{MinSize: DefaultDupMinSize},
		Updates:    Updates{Mode: UpdatesAuto},
	}
}

// Normalize returns s with every value made valid: unknown choices become
// their default, numbers are clamped, lists are trimmed, deduplicated and
// capped, and entries that must be absolute paths but are not are dropped.
func Normalize(s Settings) Settings {
	d := Defaults()
	s.Version = CurrentVersion

	s.Scan.Exclude = cleanList(s.Scan.Exclude, validExclude, false)
	s.Scan.Workers = min(max(s.Scan.Workers, 0), MaxWorkers)
	if s.Scan.LastPath != "" && !filepath.IsAbs(s.Scan.LastPath) {
		s.Scan.LastPath = ""
	}

	s.Display.Theme = oneOf(s.Display.Theme, d.Display.Theme, ThemeLight, ThemeDark)
	s.Display.SizeMode = oneOf(s.Display.SizeMode, d.Display.SizeMode, SizeOnDisk)
	s.Display.Units = oneOf(s.Display.Units, d.Display.Units, UnitsDecimal)
	s.Display.Density = oneOf(s.Display.Density, d.Display.Density, DensityCompact)
	columns := make([]string, 0, len(TreeColumns))
	for _, c := range TreeColumns {
		if slices.Contains(s.Display.Columns, c) {
			columns = append(columns, c)
		}
	}
	s.Display.Columns = columns

	s.Cleanup.DisabledRules = cleanList(s.Cleanup.DisabledRules, func(string) bool { return true }, false)
	if s.Cleanup.StaleMonths <= 0 {
		s.Cleanup.StaleMonths = d.Cleanup.StaleMonths
	}
	s.Cleanup.StaleMonths = min(s.Cleanup.StaleMonths, MaxStaleMonths)
	s.Cleanup.Ignored = cleanList(s.Cleanup.Ignored, filepath.IsAbs, true)

	s.FileActions.Protected = cleanList(s.FileActions.Protected, filepath.IsAbs, true)

	s.Elevation.Offer = oneOf(s.Elevation.Offer, d.Elevation.Offer, ElevationNever)

	s.Snapshots.AutosaveKeep = min(max(s.Snapshots.AutosaveKeep, 1), MaxAutosaveKeep)

	s.Treemap.Coloring = oneOf(s.Treemap.Coloring, d.Treemap.Coloring, ColorByType, ColorByAge)
	s.Integration = normalizeIntegration(s.Integration)
	if s.Duplicates.MinSize <= 0 {
		s.Duplicates.MinSize = d.Duplicates.MinSize
	}
	s.Duplicates.MinSize = min(s.Duplicates.MinSize, MaxDupMinSize)
	s.Updates.Mode = oneOf(s.Updates.Mode, d.Updates.Mode, UpdatesNotify, UpdatesOff)
	return s
}

// normalizeIntegration makes the integration settings valid.
func normalizeIntegration(in Integration) Integration {
	in.CloseToTray = in.CloseToTray && in.Tray
	if !slices.Contains(HistoryIntervals, in.HistoryMinutes) {
		// The nearest offered interval that is not shorter, else the longest.
		next := 0
		for _, m := range HistoryIntervals {
			if m >= in.HistoryMinutes {
				next = m
				break
			}
			next = m
		}
		in.HistoryMinutes = next
	}
	in.AlertPercent = clampAlert(in.AlertPercent, defaultAlertPct, MaxAlertPercent)
	in.AlertGB = min(max(in.AlertGB, 0), MaxAlertGB)
	drives := make([]DriveAlert, 0, len(in.Drives))
	seen := map[string]bool{}
	for _, d := range in.Drives {
		d.Path = strings.TrimSpace(d.Path)
		key := d.Path
		if foldNames() {
			key = strings.ToLower(key)
		}
		if d.Path == "" || len(d.Path) > maxEntryLen || !filepath.IsAbs(d.Path) || seen[key] {
			continue
		}
		seen[key] = true
		d.Percent = clampAlert(d.Percent, in.AlertPercent, MaxAlertPercent)
		d.GB = min(max(d.GB, 0), MaxAlertGB)
		drives = append(drives, d)
		if len(drives) == maxDrives {
			break
		}
	}
	in.Drives = drives
	in.Health.TempHDD = clampTemp(in.Health.TempHDD)
	in.Health.TempSSD = clampTemp(in.Health.TempSSD)
	if in.Health.WearPercent <= 0 {
		in.Health.WearPercent = DefaultHealthWear
	}
	in.Health.WearPercent = min(max(in.Health.WearPercent, MinHealthWear), 100)
	return in
}

// clampTemp returns t within MinHealthTemp..MaxHealthTemp, 0 (automatic)
// if it is not positive.
func clampTemp(t int) int {
	if t <= 0 {
		return 0
	}
	return min(max(t, MinHealthTemp), MaxHealthTemp)
}

// clampAlert returns p within 1..maxPct, def if p is not positive.
func clampAlert(p, def, maxPct int) int {
	if p <= 0 {
		return def
	}
	return min(p, maxPct)
}

// oneOf returns v if it is def or one of others, else def.
func oneOf[T comparable](v, def T, others ...T) T {
	if v == def || slices.Contains(others, v) {
		return v
	}
	return def
}

// cleanList trims the entries, drops empty, invalid and overlong ones and
// duplicates (ignoring case where file names do), and caps the length.
// Paths are cleaned. It never returns nil, so JSON gets [] rather than null.
func cleanList(list []string, valid func(string) bool, paths bool) []string {
	out := make([]string, 0, len(list))
	seen := map[string]bool{}
	for _, e := range list {
		e = strings.TrimSpace(e)
		if e == "" || len(e) > maxEntryLen || !valid(e) {
			continue
		}
		if paths {
			e = filepath.Clean(e)
		}
		key := e
		if foldNames() {
			key = strings.ToLower(e)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, e)
		if len(out) == maxListLen {
			break
		}
	}
	return out
}

// foldNames reports whether file names are compared ignoring case, as the
// file systems of Windows and macOS do by default.
func foldNames() bool { return runtime.GOOS == "windows" || runtime.GOOS == "darwin" }

// validExclude accepts a name pattern (no path separator) or an absolute path.
func validExclude(e string) bool {
	if IsPathPattern(e) {
		return filepath.IsAbs(e)
	}
	return true
}

// IsPathPattern reports whether an exclude entry is a path rather than a
// name pattern: it contains a path separator.
func IsPathPattern(e string) bool {
	return strings.ContainsRune(e, '/') || (filepath.Separator == '\\' && strings.ContainsRune(e, '\\'))
}

// Clone returns a copy of s that shares no slices with it.
func (s Settings) Clone() Settings {
	s.Scan.Exclude = slices.Clone(s.Scan.Exclude)
	s.Cleanup.DisabledRules = slices.Clone(s.Cleanup.DisabledRules)
	s.Cleanup.Ignored = slices.Clone(s.Cleanup.Ignored)
	s.FileActions.Protected = slices.Clone(s.FileActions.Protected)
	s.Integration.Drives = slices.Clone(s.Integration.Drives)
	return s
}
