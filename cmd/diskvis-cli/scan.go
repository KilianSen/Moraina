package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"diskvis/internal/scan"
)

var errInterrupted = errors.New("interrupted")

type scanFlags struct {
	report  reportOptions
	mode    string
	minSize sizeFlag
	json    bool
	flat    bool
	csv     bool
	quiet   bool
	scan    scan.Options
}

func runScan(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("scan", "scan [flags] [path]", stderr)
	var f scanFlags
	fs.IntVar(&f.report.depth, "depth", 1, "levels below the root to print (-1 = all)")
	fs.IntVar(&f.report.top, "top", 0, "print only the largest `N` entries per folder (0 = all)")
	fs.StringVar(&f.mode, "mode", "size", "measure by logical `size` or space allocated on disk (alloc)")
	fs.Var(&f.minSize, "min-size", "hide entries smaller than `SIZE`, e.g. 100MB (binary units)")
	fs.IntVar(&f.report.files, "files", 0, "also list the `N` largest files")
	fs.BoolVar(&f.json, "json", false, "print JSON (a tree; see -flat)")
	fs.BoolVar(&f.flat, "flat", false, "with -json, print the entries as a flat list instead of a tree")
	fs.BoolVar(&f.csv, "csv", false, "print CSV, one row per entry")
	fs.BoolVar(&f.quiet, "quiet", false, "no progress on stderr")
	addScanOptionFlags(fs, &f.scan)
	root, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if err := f.validate(); err != nil {
		return err
	}

	s, err := runScanner(ctx, root, f.scan, !f.quiet && isTerminal(stderr), stderr)
	if err != nil {
		return err
	}
	r := buildReport(s, f.report)
	switch {
	case f.json:
		err = writeJSON(stdout, r, f.flat)
	case f.csv:
		err = writeCSV(stdout, r)
	default:
		err = writeTable(stdout, r)
	}
	if err != nil {
		return err
	}
	if r.Errors > 0 && !f.quiet && (f.json || f.csv) {
		_, _ = fmt.Fprintf(stderr, "warning: %s folders could not be read (run as administrator/root to include them)\n", thousands(r.Errors))
	}
	return nil
}

func (f *scanFlags) validate() error {
	switch f.mode {
	case "size", "alloc":
		f.report.mode = scan.ParseMode(f.mode)
	default:
		return usagef("-mode must be size or alloc, not %q", f.mode)
	}
	if f.json && f.csv {
		return usagef("-json and -csv cannot be combined")
	}
	if f.flat && !f.json {
		return usagef("-flat needs -json")
	}
	if f.report.depth < -1 {
		return usagef("-depth must be -1 (all) or more")
	}
	if f.report.top < 0 || f.report.files < 0 || f.scan.Workers < 0 {
		return usagef("-top, -files and -workers cannot be negative")
	}
	f.report.minSize = int64(f.minSize)
	return nil
}

// addScanOptionFlags registers the flags shared by scan and bench.
func addScanOptionFlags(fs *flag.FlagSet, o *scan.Options) {
	fs.IntVar(&o.Workers, "workers", 0, "folders read in parallel (0 = 2 per CPU, 8 to 64)")
	fs.BoolVar(&o.OneFileSystem, "one-file-system", true, "stay on the filesystem of the path; -one-file-system=false crosses mount points")
	fs.BoolVar(&o.StdLister, "std-lister", false, "use the portable standard-library lister instead of the native one")
}

// runScanner scans root to the end, showing progress on stderr if asked.
// An interrupt cancels the scan and returns errInterrupted.
func runScanner(ctx context.Context, root string, opts scan.Options, progress bool, stderr io.Writer) (*scan.Scan, error) {
	s, err := scan.Start(root, 1, opts)
	if err != nil {
		return nil, err
	}
	var pl progressLine
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-s.Done():
			if progress {
				pl.clear(stderr)
			}
			return s, nil
		case <-ctx.Done():
			s.Cancel()
			<-s.Done()
			if progress {
				pl.clear(stderr)
			}
			return nil, errInterrupted
		case <-tick.C:
			if progress {
				pl.show(stderr, s.Progress())
			}
		}
	}
}

// progressLine redraws one status line in place with carriage returns. It
// pads with spaces instead of using ANSI erase codes, which older Windows
// consoles do not understand.
type progressLine struct{ width int }

const progressMax = 100

func (pl *progressLine) show(w io.Writer, p scan.Progress) {
	line := fmt.Sprintf("scanning: %s files, %s folders, %s, %ds  ",
		thousands(p.Files), thousands(p.Dirs), humanSize(p.Bytes), p.ElapsedMs/1000)
	if room := progressMax - len(line); room > 10 && p.Current != "" {
		cur := []rune(p.Current)
		if len(cur) > room {
			cur = append([]rune("..."), cur[len(cur)-room+3:]...)
		}
		line += string(cur)
	}
	pad := max(pl.width-len(line), 0)
	_, _ = fmt.Fprint(w, "\r"+line+strings.Repeat(" ", pad))
	pl.width = len(line)
}

func (pl *progressLine) clear(w io.Writer) {
	if pl.width > 0 {
		_, _ = fmt.Fprint(w, "\r"+strings.Repeat(" ", pl.width)+"\r")
		pl.width = 0
	}
}

// isTerminal reports whether w is a character device (a console or tty).
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
