package main

import (
	"path/filepath"
	"runtime"
	"strings"
)

// launchArgs is what DiskVis understands on its command line.
type launchArgs struct {
	// scanPath is the folder to scan at startup, "" for the welcome screen.
	scanPath string
	// openPath is a saved scan (.diskvis) to open at startup.
	openPath string
	// tray starts DiskVis minimised to the tray (as the autostart entry
	// does).
	tray bool
	// embedding: Windows started DiskVis to deliver a click on one of its
	// notifications (COM passes -Embedding to a toast activator that is
	// not running); the notifications service must start to receive it.
	embedding bool
}

// parseArgs reads the command line (without the program name):
//
//	diskvis --scan <path>     scan path at startup (also --scan=<path>, -scan)
//	diskvis <path>            the same, as "Open with" and context menus pass it
//	diskvis --open <file>     open a saved scan (also --open=<file>, -open)
//	diskvis <file>.diskvis    the same, as a file association passes it
//	diskvis --tray            start minimised to the tray (autostart)
//	diskvis -Embedding        a notification was clicked (Windows, COM)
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
	var out launchArgs
	var bare string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			if bare == "" && i+1 < len(args) {
				bare = args[i+1]
			}
			i = len(args)
		case a == "--scan" || a == "-scan":
			if i+1 < len(args) {
				out.scanPath = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--scan=") || strings.HasPrefix(a, "-scan="):
			out.scanPath = a[strings.IndexByte(a, '=')+1:]
		case a == "--open" || a == "-open":
			if i+1 < len(args) {
				out.openPath = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--open=") || strings.HasPrefix(a, "-open="):
			out.openPath = a[strings.IndexByte(a, '=')+1:]
		case a == "--tray" || a == "-tray":
			out.tray = true
		case strings.EqualFold(a, "-Embedding") || strings.EqualFold(a, "/Embedding"):
			out.embedding = true
		case strings.HasPrefix(a, "-") && len(a) > 1:
			// Not ours. A path never starts with "-" here: an absolute
			// path starts with "/", a drive or "\\".
		case bare == "":
			bare = a
		}
	}
	// The toast activator's command line, as Wails registers it, is
	// "diskvis.exe" %1: COM does not fill in the %1.
	if out.embedding && bare == "%1" {
		bare = ""
	}
	return out.resolve(bare, dir)
}

// resolve makes a bare path the saved scan to open or the folder to scan,
// and the paths absolute (relative to dir if given).
func (out launchArgs) resolve(bare, dir string) launchArgs {
	if out.openPath == "" && strings.EqualFold(filepath.Ext(bare), snapshotExt) {
		out.openPath, bare = bare, ""
	}
	if out.scanPath == "" && out.openPath == "" {
		out.scanPath = bare
	}
	for _, p := range []*string{&out.scanPath, &out.openPath} {
		*p = fixQuotedRoot(*p)
		if *p != "" && dir != "" && !filepath.IsAbs(*p) {
			*p = filepath.Join(dir, *p)
		}
		if *p != "" {
			if abs, err := filepath.Abs(*p); err == nil {
				*p = abs
			}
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
