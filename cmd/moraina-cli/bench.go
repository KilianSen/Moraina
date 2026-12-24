package main

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"time"

	"moraina/internal/scan"
)

// runBench scans a directory and prints timings, totals, memory use and
// the largest entries; useful for profiling the scanner and the queries
// the GUI runs.
func runBench(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cmd := newCommand("bench", "bench [flags] [path]", stdout)
	var opts scan.Options
	addScanOptionFlags(cmd.fs, &opts)
	var compare bool
	var limit int
	cmd.fs.BoolVar(&compare, "compare-mft", false, "scan twice, by listing folders and from the NTFS master file table (needs administrator rights), and print where the results differ")
	cmd.fs.IntVar(&limit, "diffs", 40, "with -compare-mft, the largest `N` differences to print (0 = all)")
	root, err := cmd.parse(args)
	if err != nil {
		return err
	}
	if opts.Workers < 0 || limit < 0 {
		return &usageError{msg: "-workers and -diffs cannot be negative", cmd: "bench"}
	}
	if compare {
		return runCompare(ctx, root, opts, limit, stdout, stderr)
	}
	s, err := runScanner(ctx, root, opts, false, stderr)
	if err != nil {
		return err
	}
	p := s.Progress()

	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	secs := time.Duration(p.ElapsedMs) * time.Millisecond
	lister := "native lister"
	switch {
	case p.Method == string(scan.MethodMFT):
		lister = "master file table"
	case opts.StdLister:
		lister = "std lister"
	}
	w := &errWriter{w: stdout}
	w.printf("%s: %s files, %s dirs, %s (on disk %s), %d errors in %v (%.0f entries/s, %s), heap %s\n",
		escapeControl(p.RootPath), thousands(p.Files), thousands(p.Dirs), humanSize(p.Bytes), humanSize(s.Tree.Root.Alloc()), p.Errors,
		secs, float64(p.Files+p.Dirs)/max(secs.Seconds(), 1e-3), lister, humanSize(int64(ms.HeapAlloc)))
	if why := s.MFTFallback(); why != "" {
		w.printf("master file table not used: %s\n", why)
	}

	t0 := time.Now()
	rows := s.Tree.Rows(map[uint32]bool{0: true}, scan.ModeSize, 2000)
	tRows := time.Since(t0)
	t0 = time.Now()
	top := s.Tree.TopFiles(0, 10, scan.ModeSize)
	tTop := time.Since(t0)
	t0 = time.Now()
	exts := s.Tree.Extensions(0, scan.ModeSize)
	tExt := time.Since(t0)
	t0 = time.Now()
	s.Tree.Treemap(0, scan.ModeSize)
	tTM := time.Since(t0)
	w.printf("queries: rows %v, top files %v, extensions %v, treemap %v\n", tRows, tTop, tExt, tTM)

	w.printf("\nLargest children:\n")
	for i := 1; i < min(len(rows), 11); i++ {
		w.printf("  %10s  %s\n", humanSize(rows[i].Size), escapeControl(rows[i].Name))
	}
	w.printf("\nLargest files:\n")
	for _, f := range top {
		w.printf("  %10s  %s\n", humanSize(f.Size), escapeControl(f.Name))
	}
	w.printf("\nLargest types:\n")
	for _, e := range exts[:min(len(exts), 8)] {
		w.printf("  %10s  %-8s %s files\n", humanSize(e.Size), escapeControl(e.Ext), thousands(e.Count))
	}
	return w.err
}

// errWriter remembers the first write error so a run of prints can be
// checked once.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) printf(format string, args ...any) {
	if e.err == nil {
		_, e.err = fmt.Fprintf(e.w, format, args...)
	}
}
