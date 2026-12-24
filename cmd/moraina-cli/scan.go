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

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"

	"moraina/internal/scan"
)

var errInterrupted = errors.New("interrupted")

type scanFlags struct {
	report  reportOptions
	mode    string
	minSize sizeFlag
	json    bool
	flat    bool
	csv     bool
	bom     bool
	quiet   bool
	scan    scan.Options
	// snapshot is where to save the scan for the GUI, "-" for stdout.
	snapshot string
}

func runScan(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cmd := newCommand("scan", "scan [flags] [path]", stdout)
	fs := cmd.fs
	var f scanFlags
	fs.IntVar(&f.report.Depth, "depth", 1, "levels below the root to print (-1 = all)")
	fs.IntVar(&f.report.Top, "top", 0, "print only the largest `N` entries per folder (0 = all)")
	fs.StringVar(&f.mode, "mode", "size", "measure by logical `size` or space allocated on disk (alloc)")
	fs.Var(&f.minSize, "min-size", "hide entries smaller than `SIZE`, e.g. 100MB (binary units)")
	fs.IntVar(&f.report.Files, "files", 0, "also list the `N` largest files")
	fs.BoolVar(&f.json, "json", false, "print JSON (a tree; see -flat)")
	fs.BoolVar(&f.flat, "flat", false, "with -json, print the entries as a flat list instead of a tree")
	fs.BoolVar(&f.csv, "csv", false, "print CSV, one row per entry (names starting with = + - @ get a leading ')")
	fs.BoolVar(&f.bom, "bom", false, "with -csv, start with a UTF-8 byte order mark so Excel reads the file as UTF-8")
	fs.BoolVar(&f.quiet, "quiet", false, "no progress on stderr")
	fs.StringVar(&f.snapshot, "snapshot", "", "save the scan to `FILE` (.moraina) for the Moraina app to open; - writes it to stdout instead of the report")
	addScanOptionFlags(fs, &f.scan)
	root, err := cmd.parse(args)
	if err != nil {
		return err
	}
	if err := f.validate(); err != nil {
		if ue, ok := errors.AsType[*usageError](err); ok {
			ue.cmd = "scan"
		}
		return err
	}
	if f.snapshot == "-" && stdoutIsTerminal(stdout) {
		return &usageError{cmd: "scan", msg: "-snapshot - writes binary data to stdout, which is a terminal; " +
			"redirect it to a file (> scan.moraina) or give a file name"}
	}

	s, err := runScanner(ctx, root, f.scan, !f.quiet && isTerminal(stderr), stderr)
	if err != nil {
		return err
	}
	if f.snapshot != "" {
		if err := saveSnapshot(ctx, s, f.snapshot, stdout); err != nil {
			return err
		}
		if f.snapshot == "-" {
			return nil
		}
	}
	r := buildReport(s, f.report)
	switch {
	case f.json:
		err = writeJSON(stdout, r, f.flat)
	case f.csv:
		err = writeCSV(stdout, r, f.bom)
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
		f.report.Mode = scan.ParseMode(f.mode)
	default:
		return usagef("-mode must be size or alloc, not %q", f.mode)
	}
	if f.snapshot == "-" && (f.json || f.csv) {
		return usagef("-snapshot - writes to stdout and cannot be combined with -json or -csv")
	}
	if f.json && f.csv {
		return usagef("-json and -csv cannot be combined")
	}
	if f.flat && !f.json {
		return usagef("-flat needs -json")
	}
	if f.bom && !f.csv {
		return usagef("-bom needs -csv")
	}
	if f.report.Depth < -1 {
		return usagef("-depth must be -1 (all) or more")
	}
	if f.report.Top < 0 || f.report.Files < 0 || f.scan.Workers < 0 {
		return usagef("-top, -files and -workers cannot be negative")
	}
	f.report.MinSize = int64(f.minSize)
	return nil
}

// addScanOptionFlags registers the flags shared by scan and bench.
func addScanOptionFlags(fs *flag.FlagSet, o *scan.Options) {
	fs.IntVar(&o.Workers, "workers", 0, "folders read in parallel (0 = 2 per CPU, 8 to 64)")
	fs.BoolVar(&o.OneFileSystem, "one-file-system", true, "stay on the filesystem of the path; -one-file-system=false crosses mount points")
	fs.BoolVar(&o.StdLister, "std-lister", false, "use the portable standard-library lister instead of the native one")
	fs.BoolVar(&o.FollowLinks, "follow-links", false, "descend into symbolic links and junctions to folders outside the scanned folder")
	fs.BoolVar(&o.ReadCloud, "read-cloud", false, "read folders whose listing is only in the cloud (OneDrive, iCloud), which downloads it")
	var exclude []string
	fs.Func("exclude", "skip files and folders by `NAME`, pattern (*.tmp) or absolute path; repeat for more", func(s string) error {
		exclude = append(exclude, s)
		o.Exclude = scan.NewExcluder(exclude)
		return nil
	})
	fs.Func("method", "how to read the tree: `auto` (the NTFS master file table when run as administrator on the root of a local NTFS volume, else listing), mft or listing", func(s string) error {
		m, err := scan.ParseMethod(s)
		o.Method = m
		return err
	})
}

// runScanner scans root to the end, showing progress on stderr if asked.
// An interrupt cancels the scan and returns errInterrupted.
func runScanner(ctx context.Context, root string, opts scan.Options, progress bool, stderr io.Writer) (*scan.Scan, error) {
	if ctx.Err() != nil {
		return nil, errInterrupted
	}
	s, err := scan.Start(root, 1, opts)
	if err != nil {
		return nil, err
	}
	pl := progressLine{columns: terminalWidth(stderr)}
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
// consoles do not understand, and stays one column short of the terminal
// width so the line never wraps (a wrapped line cannot be redrawn).
type progressLine struct {
	columns int // terminal width
	width   int // display width of the line on screen
}

func (pl *progressLine) show(w io.Writer, p scan.Progress) {
	line := pl.format(p)
	width := runewidth.StringWidth(line)
	pad := max(pl.width-width, 0)
	_, _ = fmt.Fprint(w, "\r"+line+strings.Repeat(" ", pad))
	pl.width = width
}

// format is the status line for p, at most pl.columns-1 cells wide.
func (pl *progressLine) format(p scan.Progress) string {
	limit := max(pl.columns-1, 20)
	line := fmt.Sprintf("scanning: %s files, %s folders, %s, %ds  ",
		thousands(p.Files), thousands(p.Dirs), humanSize(p.Bytes), p.ElapsedMs/1000)
	if runewidth.StringWidth(line) > limit {
		return runewidth.Truncate(line, limit, "")
	}
	room := limit - runewidth.StringWidth(line)
	if room <= 10 || p.Current == "" {
		return line
	}
	// Show the end of the current path, which names the folder.
	cur := escapeControl(p.Current)
	if runewidth.StringWidth(cur) > room {
		cur = "..." + truncateLeft(cur, room-3)
	}
	return line + cur
}

// truncateLeft returns the longest suffix of s at most width cells wide.
func truncateLeft(s string, width int) string {
	r := []rune(s)
	w := 0
	i := len(r)
	for i > 0 {
		cw := runewidth.RuneWidth(r[i-1])
		if w+cw > width {
			break
		}
		w += cw
		i--
	}
	return string(r[i:])
}

func (pl *progressLine) clear(w io.Writer) {
	if pl.width > 0 {
		_, _ = fmt.Fprint(w, "\r"+strings.Repeat(" ", pl.width)+"\r")
		pl.width = 0
	}
}

// stdoutIsTerminal reports whether stdout is a console or tty (tests
// replace it).
var stdoutIsTerminal = isTerminal

// isTerminal reports whether w is a console or tty.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// terminalWidth is the width of the terminal w writes to, or 80.
func terminalWidth(w io.Writer) int {
	if f, ok := w.(*os.File); ok {
		if cols, _, err := term.GetSize(int(f.Fd())); err == nil && cols > 0 {
			return cols
		}
	}
	return 80
}
