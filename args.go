package main

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"moraina/internal/update"
)

// LaunchTab is a tab to open at startup: a folder to scan or a saved scan to
// open.
type LaunchTab struct {
	// Kind is "scan", "open" or "new" (an empty tab: no path).
	Kind string `json:"kind"`
	Path string `json:"path"`
}

// The kinds of LaunchTab.
const (
	tabScan = "scan"
	tabOpen = "open"
	tabNew  = "new"
)

// launchArgs is what Moraina understands on its command line.
type launchArgs struct {
	// scanPath is the folder to scan at startup, "" for the welcome screen
	// (the first one, if several were given).
	scanPath string
	// openPath is a saved scan (.moraina) to open at startup (the first
	// one, if several were given).
	openPath string
	// tabs lists every --scan and --open in the order given: an elevated
	// instance gets all the tabs of the one it replaces (elevation_tabs.go).
	tabs []LaunchTab
	// active is the index in tabs of the tab to show first, -1 if not given.
	active int
	// tray starts Moraina minimised to the tray (as the autostart entry
	// does).
	tray bool
	// embedding: Windows started Moraina to deliver a click on one of its
	// notifications (COM passes -Embedding to a toast activator that is
	// not running); the notifications service must start to receive it.
	embedding bool
	// waitPID is the process to wait for before starting: the Moraina
	// that restarted to update (update.WaitFlag); 0 for none.
	waitPID int
}

// parseArgs reads the command line (without the program name):
//
//	moraina --scan <path>     scan path at startup (also --scan=<path>, -scan)
//	moraina <path>            the same, as "Open with" and context menus pass it
//	moraina --open <file>     open a saved scan (also --open=<file>, -open)
//	moraina <file>.moraina    the same, as a file association passes it
//	moraina --new-tab         an empty tab (between the others)
//	moraina --tray            start minimised to the tray (autostart)
//	moraina -Embedding        a notification was clicked (Windows, COM)
//
// --scan, --open and --new-tab may be given several times, each for a tab
// of its own, with --active <n> naming the tab to show (counted from 0).
// A file association passes one bare path; a file manager opening several
// files with Moraina (Linux, %F) passes them all: each saved scan opens in
// a tab of its own, and a folder is scanned if no --scan or --open is
// given. The first tab is shown.
//
// Anything else is ignored rather than refused, so the arguments the OS
// or the toolkit add (macOS's -psn_…, WebView flags) do no harm. It does
// not use the flag package, which would exit on an unknown flag.
func parseArgs(args []string) launchArgs {
	return parseArgsIn(args, "")
}

// parseArgsIn is parseArgs with relative paths resolved against dir ("" for
// the current folder): a second instance's arguments are relative to where
// that instance was started.
func parseArgsIn(args []string, dir string) launchArgs {
	out := launchArgs{active: -1}
	var bare []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, _, _ := strings.Cut(a, "=")
		switch {
		case a == "--":
			bare = append(bare, args[i+1:]...)
			i = len(args)
		case name == "--scan" || name == "-scan" || name == "--open" || name == "-open" ||
			name == "--active" || name == "-active":
			out.tabFlag(strings.TrimLeft(name, "-"), args, &i)
		case a == "--new-tab" || a == "-new-tab":
			out.tabs = append(out.tabs, LaunchTab{Kind: tabNew})
		case name == update.WaitFlag:
			out.waitPID = waitValue(args, &i)
		case a == "--tray" || a == "-tray":
			out.tray = true
		case strings.EqualFold(a, "-Embedding") || strings.EqualFold(a, "/Embedding"):
			out.embedding = true
		case strings.HasPrefix(a, "-") && len(a) > 1:
			// Not ours. A path never starts with "-" here: an absolute
			// path starts with "/", a drive or "\\".
		default:
			bare = append(bare, a)
		}
	}
	// The toast activator's command line, as Wails registers it, is
	// "moraina.exe" %1: COM does not fill in the %1.
	if out.embedding && len(bare) == 1 && bare[0] == "%1" {
		bare = nil
	}
	return out.resolve(bare, dir)
}

// waitValue reads the process ID of --wait-pid at args[*i], given after
// "=" or as the next argument (then skipped); 0 if it is not a number.
func waitValue(args []string, i *int) int {
	_, v, found := strings.Cut(args[*i], "=")
	if !found && *i+1 < len(args) {
		*i++
		v = args[*i]
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// tabFlag reads --scan, --open or --active (name without dashes) at
// args[*i]: its value follows "=" or is the next argument (then skipped).
func (out *launchArgs) tabFlag(name string, args []string, i *int) {
	v, ok := "", false
	if _, after, found := strings.Cut(args[*i], "="); found {
		v, ok = after, true
	} else if *i+1 < len(args) {
		*i++
		v, ok = args[*i], true
	}
	switch {
	case !ok:
	case name == "active":
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			out.active = n
		}
	default:
		out.tabs = append(out.tabs, LaunchTab{Kind: name, Path: v})
	}
}

// hasKind reports whether one of the tabs is of kind.
func (out launchArgs) hasKind(kind string) bool {
	for _, t := range out.tabs {
		if t.Kind == kind {
			return true
		}
	}
	return false
}

// resolve makes the bare paths saved scans to open or folders to scan
// (only without --scan and --open), and the paths absolute (relative to
// dir if given).
func (out launchArgs) resolve(bare []string, dir string) launchArgs {
	flagged := out.hasKind(tabScan) || out.hasKind(tabOpen)
	opens := !out.hasKind(tabOpen)
	for _, b := range bare {
		switch {
		case b == "":
		case opens && strings.EqualFold(filepath.Ext(b), snapshotExt):
			out.tabs = append(out.tabs, LaunchTab{Kind: tabOpen, Path: b})
		case !flagged:
			out.tabs = append(out.tabs, LaunchTab{Kind: tabScan, Path: b})
		}
	}
	tabs := make([]LaunchTab, 0, len(out.tabs))
	for _, t := range out.tabs {
		if t.Kind == tabNew {
			tabs = append(tabs, t)
			continue
		}
		p := fixQuotedRoot(t.Path)
		if p == "" {
			continue
		}
		if dir != "" && !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		tabs = append(tabs, LaunchTab{Kind: t.Kind, Path: p})
	}
	out.tabs = tabs
	if out.active >= len(tabs) {
		out.active = -1
	}
	for _, t := range tabs {
		if t.Kind == tabScan && out.scanPath == "" {
			out.scanPath = t.Path
		}
		if t.Kind == tabOpen && out.openPath == "" {
			out.openPath = t.Path
		}
	}
	return out
}

// fixQuotedRoot undoes a quirk of Windows command lines: "C:\" (as
// Explorer passes a drive for "%V") reads as C:" because a backslash
// escapes the closing quote. A quote cannot be part of a Windows path, so a
// trailing one stands for the backslash.
func fixQuotedRoot(p string) string {
	if runtime.GOOS == "windows" {
		if trimmed, ok := strings.CutSuffix(p, `"`); ok {
			return trimmed + `\`
		}
	}
	return p
}
