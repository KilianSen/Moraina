package main

import (
	"path/filepath"
	"strings"
)

// launchArgs is what DiskVis understands on its command line.
type launchArgs struct {
	// scanPath is the folder to scan at startup, "" for the welcome screen.
	scanPath string
}

// parseArgs reads the command line (without the program name):
//
//	diskvis --scan <path>     scan path at startup (also --scan=<path>, -scan)
//	diskvis <path>            the same, as "Open with" and context menus pass it
//
// Anything else is ignored rather than refused, so the arguments the OS
// or the toolkit add (macOS's -psn_…, WebView flags) do no harm. It does
// not use the flag package, which would exit on an unknown flag.
func parseArgs(args []string) launchArgs {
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
		case strings.HasPrefix(a, "-") && len(a) > 1:
			// Not ours. A path never starts with "-" here: an absolute
			// path starts with "/", a drive or "\\".
		case bare == "":
			bare = a
		}
	}
	if out.scanPath == "" {
		out.scanPath = bare
	}
	if out.scanPath != "" {
		if abs, err := filepath.Abs(out.scanPath); err == nil {
			out.scanPath = abs
		}
	}
	return out
}
