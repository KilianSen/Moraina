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
// add (integration: context menu, tray, start with the system) go next to the others; until then their keys are kept in the
// file untouched.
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
}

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

// ElevationOffer says whether DiskVis offers to rescan as administrator.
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
)

// Defaults returns the settings of a fresh install.
func Defaults() Settings {
	return Settings{
		Version: CurrentVersion,
		Scan: Scan{
			Exclude:   []string{},
			SkipCloud: true,
		},
		Display: Display{
			Theme:      ThemeSystem,
			SizeMode:   SizeLogical,
			Units:      UnitsBinary,
			ShowHidden: true,
			Density:    DensityComfortable,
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
	return s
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
	return s
}
