// Command scanbench scans a directory without the GUI and prints timings,
// totals and the largest entries. Useful for profiling the scanner.
//
//	go run ./cmd/scanbench C:\Users
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"

	"diskvis/internal/scan"
)

func main() {
	workers := flag.Int("workers", 0, "parallel directory readers (0 = default)")
	std := flag.Bool("std", false, "use the portable standard-library lister")
	flag.Parse()
	root := "."
	if flag.NArg() > 0 {
		root = flag.Arg(0)
	}

	s, err := scan.Start(root, 1, scan.Options{Workers: *workers, OneFileSystem: true, StdLister: *std})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	<-s.Done()
	p := s.Progress()

	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	secs := time.Duration(p.ElapsedMs) * time.Millisecond
	fmt.Printf("%s: %d files, %d dirs, %s (on disk %s), %d errors in %v (%.0f entries/s), heap %s\n",
		p.RootPath, p.Files, p.Dirs, human(p.Bytes), human(s.Tree.Root.Alloc()), p.Errors, secs,
		float64(p.Files+p.Dirs)/secs.Seconds(), human(int64(ms.HeapAlloc)))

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
	fmt.Printf("queries: rows %v, top files %v, extensions %v, treemap %v\n", tRows, tTop, tExt, tTM)

	fmt.Println("\nLargest children:")
	for i := 1; i < min(len(rows), 11); i++ {
		fmt.Printf("  %10s  %s\n", human(rows[i].Size), rows[i].Name)
	}
	fmt.Println("\nLargest files:")
	for _, f := range top {
		fmt.Printf("  %10s  %s\n", human(f.Size), f.Name)
	}
	fmt.Println("\nLargest types:")
	for _, e := range exts[:min(len(exts), 8)] {
		fmt.Printf("  %10s  %-8s %d files\n", human(e.Size), e.Ext, e.Count)
	}
}

func human(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
