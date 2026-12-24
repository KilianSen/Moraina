package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/scan"
	"moraina/internal/settings"
)

func TestExportReportTo(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "dl", "bvh.zip"), 2<<20)
	writeFile(t, filepath.Join(root, "dl", "bvh", "a.bvh"), 3<<20)
	writeFile(t, filepath.Join(root, "notes.txt"), 1500)
	s := &DiskService{}
	if _, err := s.store().Update(func(v *settings.Settings) { v.Display.Units = settings.UnitsDecimal }); err != nil {
		t.Fatal(err)
	}
	sc := s.testScan(t, root)
	out := t.TempDir()
	for _, format := range []string{FormatHTML, FormatXLSX, FormatCSV, FormatText} {
		path := filepath.Join(out, "report"+exportExt[format])
		if err := s.exportReportTo(sc.Generation, sc.Tree.Root.ID, ExportOptions{Format: format, Depth: -1, Files: 5, Mode: "size"}, path); err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 {
			t.Fatalf("%s: %v, %d bytes", format, err, len(data))
		}
		switch format {
		case FormatHTML:
			for _, want := range []string{"bvh.zip", "Archives beside their extracted folder", "5.24 MB"} {
				if !strings.Contains(string(data), want) {
					t.Errorf("html lacks %q", want)
				}
			}
		case FormatCSV:
			if !strings.HasPrefix(string(data), "\uFEFFsection,") {
				t.Errorf("csv starts %q", data[:20])
			}
		case FormatText:
			if !strings.Contains(string(data), "  dl/  5.24 MB") {
				t.Errorf("text:\n%s", data)
			}
		case FormatXLSX:
			if string(data[:2]) != "PK" {
				t.Error("xlsx is not a zip")
			}
		}
	}
	if err := s.exportReportTo(sc.Generation+1, sc.Tree.Root.ID, ExportOptions{Format: FormatCSV}, filepath.Join(out, "x.csv")); err == nil {
		t.Error("export of an older generation's IDs")
	}
	if got := reportName(sc, sc.Tree.Root.ID, ".html"); !strings.HasSuffix(got, ".html") || strings.ContainsAny(got, `\/:`) {
		t.Errorf("reportName = %q", got)
	}
}

func TestInsightsService(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "dl", "bvh.zip"), 2<<20)
	writeFile(t, filepath.Join(root, "dl", "bvh", "a.bvh"), 3<<20)
	s := &DiskService{}
	if _, err := s.Insights(1, 0, "size"); err == nil {
		t.Fatal("insights without a scan")
	}
	sc := s.testScan(t, root)
	info, err := s.Insights(sc.Generation, sc.Tree.Root.ID, "size")
	if err != nil || info.Pending || info.Result == nil || len(info.Result.Groups) != 1 {
		t.Fatalf("insights = %+v, %v", info, err)
	}
	again, _ := s.Insights(sc.Generation, sc.Tree.Root.ID, "size")
	if again.Result != info.Result {
		t.Error("not cached")
	}
	// Ignoring the archive changes the result.
	path := info.Result.Groups[0].Findings[0].Items[0].Path
	if _, err := s.store().Update(func(v *settings.Settings) { v.Cleanup.Ignored = []string{path} }); err != nil {
		t.Fatal(err)
	}
	if after, _ := s.Insights(sc.Generation, sc.Tree.Root.ID, "size"); len(after.Result.Groups) != 0 {
		t.Errorf("ignored archive still found: %+v", after.Result.Groups)
	}
}

// TestInsightsStale: after the tree changed, the last insights are served
// marked stale, without the items that are gone, and worked out again in
// the background once they are old enough or the totals moved enough.
func TestInsightsStale(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "dl", "bvh.zip"), 2<<20)
	writeFile(t, filepath.Join(root, "dl", "bvh", "a.bvh"), 3<<20)
	writeFile(t, filepath.Join(root, "big", "data.bin"), 10<<20)
	s := &DiskService{}
	sc := s.testScan(t, root)
	tab, err := s.tabFor(sc.Generation)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tab.insights.now = func() time.Time { return now }
	get := func() InsightsInfo {
		t.Helper()
		info, err := s.Insights(sc.Generation, sc.Tree.Root.ID, "size")
		if err != nil || info.Result == nil {
			t.Fatalf("insights = %+v, %v", info, err)
		}
		return info
	}
	waitFresh := func() InsightsInfo {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			tab.insights.mu.Lock()
			running := tab.insights.running
			tab.insights.mu.Unlock()
			if info := get(); !running && !info.Stale {
				return info
			}
			if time.Now().After(deadline) {
				t.Fatal("insights stay stale")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	first := get()
	if first.Stale || len(first.Result.Groups) != 1 {
		t.Fatalf("first insights = %+v", first)
	}

	// A small change (well below 1% of the totals): stale, not worked out.
	writeFile(t, filepath.Join(root, "small.bin"), 1000)
	if _, err := sc.Refresh([]scan.Dirty{{Path: root}}); err != nil {
		t.Fatal(err)
	}
	if info := get(); !info.Stale || len(info.Result.Groups) != 1 {
		t.Fatalf("after a small change: %+v", info)
	}
	tab.insights.mu.Lock()
	running := tab.insights.running // set and cleared under mu
	tab.insights.mu.Unlock()
	if running {
		t.Fatal("worked out again for a small change")
	}
	// A minute later they are worked out again.
	now = now.Add(insightsMaxAge)
	get()
	if info := waitFresh(); len(info.Result.Groups) != 1 {
		t.Fatalf("after a minute: %+v", info)
	}

	// The extracted folder is removed: the stale result leaves out the
	// finding that shows it. The totals move by more than 1% (3 of 15
	// MiB), so they are worked out again at once.
	if err := os.RemoveAll(filepath.Join(root, "dl", "bvh")); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.Refresh([]scan.Dirty{{Path: filepath.Join(root, "dl")}}); err != nil {
		t.Fatal(err)
	}
	tab.insights.mu.Lock()
	tab.insights.running = true // hold the background run back
	tab.insights.mu.Unlock()
	if info := get(); !info.Stale || len(info.Result.Groups) != 0 {
		t.Fatalf("stale insights with an item that is gone: %+v", info.Result.Groups)
	}
	tab.insights.mu.Lock()
	tab.insights.running = false
	tab.insights.mu.Unlock()
	get()
	if info := waitFresh(); len(info.Result.Groups) != 0 {
		t.Fatalf("after the folder is gone: %+v", info.Result.Groups)
	}

	// RefreshInsights works them out at once.
	writeFile(t, filepath.Join(root, "dl", "bvh", "a.bvh"), 3<<20)
	if _, err := sc.Refresh([]scan.Dirty{{Path: filepath.Join(root, "dl")}}); err != nil {
		t.Fatal(err)
	}
	tab.insights.mu.Lock()
	tab.insights.running = true
	tab.insights.mu.Unlock()
	info, err := s.RefreshInsights(sc.Generation, sc.Tree.Root.ID, "size")
	if err != nil || info.Stale || len(info.Result.Groups) != 1 {
		t.Fatalf("RefreshInsights = %+v, %v", info, err)
	}
}
