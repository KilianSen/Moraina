package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"diskvis/internal/scan"
)

// runCompare scans root by listing folders and from the master file
// table, and prints the totals of both and the largest differences.
func runCompare(ctx context.Context, root string, opts scan.Options, limit int, stdout, stderr io.Writer) error {
	opts.Method = scan.MethodListing
	t0 := time.Now()
	listing, err := runScanner(ctx, root, opts, false, stderr)
	if err != nil {
		return err
	}
	tList := time.Since(t0)
	opts.Method = scan.MethodMFT
	t0 = time.Now()
	mft, err := runScanner(ctx, root, opts, false, stderr)
	if err != nil {
		return fmt.Errorf("%w (run as administrator, on a local NTFS volume)", err)
	}
	tMFT := time.Since(t0)
	if why := mft.MFTFallback(); why != "" {
		return fmt.Errorf("reading the master file table failed, nothing to compare: %s", why)
	}

	c := scan.CompareTrees(listing.Tree, mft.Tree, limit)
	w := &errWriter{w: stdout}
	w.printf("%s\n", escapeControl(listing.Tree.RootPath))
	w.printf("  listing:           %s files, %s dirs, %s (on disk %s), %d errors in %v\n",
		thousands(c.A.Files), thousands(c.A.Dirs), humanSize(c.A.Size), humanSize(c.A.Alloc), listing.Progress().Errors, tList.Round(time.Millisecond))
	w.printf("  master file table: %s files, %s dirs, %s (on disk %s) in %v\n",
		thousands(c.B.Files), thousands(c.B.Dirs), humanSize(c.B.Size), humanSize(c.B.Alloc), tMFT.Round(time.Millisecond))
	w.printf("  difference:        %+d files, %+d dirs, %s, on disk %s\n",
		c.B.Files-c.A.Files, c.B.Dirs-c.A.Dirs, signedSize(c.B.Size-c.A.Size), signedSize(c.B.Alloc-c.A.Alloc))
	if c.Count == 0 {
		w.printf("\nNo differences.\n")
		return w.err
	}
	w.printf("\n%s differences, largest first (listing -> master file table):\n", thousands(int64(c.Count)))
	for _, d := range c.Diffs {
		w.printf("  %-40s %s\n", describe(d), escapeControl(d.Path))
	}
	w.printf(`
Expected differences: files written or deleted between the two scans;
folders the listing could not read (access denied); NTFS metafiles
($MFT, $LogFile, $Extend\...) that only the master file table shows at a
volume's root; hard links, whose space each method counts at whichever
link it meets first.
`)
	return w.err
}

// describe sums up one difference.
func describe(d scan.PathDiff) string {
	switch {
	case d.A.Kind == "":
		return fmt.Sprintf("only in MFT: %s %s", d.B.Kind, humanSize(d.B.Size))
	case d.B.Kind == "":
		return fmt.Sprintf("only listed: %s %s", d.A.Kind, humanSize(d.A.Size))
	case d.A.Kind != d.B.Kind:
		return fmt.Sprintf("%s -> %s", d.A.Kind, d.B.Kind)
	case d.A.Size != d.B.Size:
		return fmt.Sprintf("size %s -> %s", humanSize(d.A.Size), humanSize(d.B.Size))
	}
	return fmt.Sprintf("on disk %s -> %s", humanSize(d.A.Alloc), humanSize(d.B.Alloc))
}

func signedSize(n int64) string {
	if n < 0 {
		return "-" + humanSize(-n)
	}
	return "+" + humanSize(n)
}
