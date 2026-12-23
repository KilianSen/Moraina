package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"diskvis/internal/configdir"
	"diskvis/internal/settings"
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
		if err := s.ExportReportTo(sc.Generation, sc.Tree.Root.ID, ExportOptions{Format: format, Depth: -1, Files: 5, Mode: "size"}, path); err != nil {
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
	if err := s.ExportReportTo(sc.Generation+1, sc.Tree.Root.ID, ExportOptions{Format: FormatCSV}, filepath.Join(out, "x.csv")); err == nil {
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
