package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"moraina/internal/report"
	"moraina/internal/scan"
	"moraina/internal/settings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Report export: the focused folder (or the whole scan) as an HTML page,
// an Excel workbook, CSV or indented text, following the display settings
// (units, hidden items) and the size the views measure by.

// Export formats.
const (
	FormatHTML = "html"
	FormatXLSX = "xlsx"
	FormatCSV  = "csv"
	FormatText = "text"
)

// ExportOptions say what a report holds.
type ExportOptions struct {
	// Format is html, xlsx, csv or text.
	Format string `json:"format"`
	// Depth is how many levels below the folder the tree goes; -1 is all.
	Depth int `json:"depth"`
	// Top caps the entries per folder (the rest become one "more" entry);
	// 0 is no cap.
	Top int `json:"top"`
	// Files is how many of the largest files to list.
	Files int `json:"files"`
	// Mode is the size measured: "size" or "alloc".
	Mode string `json:"mode"`
}

// exportExt is the file extension of each format.
var exportExt = map[string]string{FormatHTML: ".html", FormatXLSX: ".xlsx", FormatCSV: ".csv", FormatText: ".txt"}

// exportFilter is the save dialog's filter of each format.
var exportFilter = map[string][2]string{
	FormatHTML: {"HTML report", "*.html"},
	FormatXLSX: {"Excel workbook", "*.xlsx"},
	FormatCSV:  {"CSV (Excel, UTF-8)", "*.csv"},
	FormatText: {"Text", "*.txt"},
}

// ExportReport asks where to save the report of the node id and writes it
// there. It returns the path, or "" if the user cancelled.
func (s *DiskService) ExportReport(generation int, id uint32, opts ExportOptions) (string, error) {
	if serverMode {
		return "", errServerMode
	}
	sc, err := s.exportScan(generation, id)
	if err != nil {
		return "", err
	}
	ext, ok := exportExt[opts.Format]
	if !ok {
		return "", fmt.Errorf("unknown report format %q", opts.Format)
	}
	filter := exportFilter[opts.Format]
	path, err := application.Get().Dialog.SaveFile().
		SetMessage("Export a report").
		SetFilename(reportName(sc, id, ext)).
		AddFilter(filter[0], filter[1]).
		CanCreateDirectories(true).
		PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	if filepath.Ext(path) == "" {
		path += ext
	}
	return path, s.exportReportTo(generation, id, opts, path)
}

// exportReportTo writes the report of the node id to path. Not bound: the
// frontend exports through ExportReport, whose path the user picked.
func (s *DiskService) exportReportTo(generation int, id uint32, opts ExportOptions, path string) error {
	sc, err := s.exportScan(generation, id)
	if err != nil {
		return err
	}
	var reportErr error
	err = settings.SaveAtomicFunc(path, func(w io.Writer) error {
		reportErr = s.writeReport(w, sc, id, opts)
		return reportErr
	})
	switch {
	case reportErr != nil:
		return reportErr
	case err != nil:
		return fmt.Errorf("could not save the report: %w", err)
	}
	return nil
}

// CopyTreeText puts the tree below the node id, depth levels deep, on the
// clipboard as indented text and returns it.
func (s *DiskService) CopyTreeText(generation int, id uint32, depth int, mode string) (string, error) {
	sc, err := s.exportScan(generation, id)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := s.writeReport(&buf, sc, id, ExportOptions{Format: FormatText, Depth: depth, Mode: mode}); err != nil {
		return "", err
	}
	text := buf.String()
	if runtime.GOOS == "windows" {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if !application.Get().Clipboard.SetText(text) {
		return "", errors.New("could not copy to the clipboard")
	}
	return text, nil
}

// exportScan returns the scan of generation once it is finished, and
// checks that id is one of its nodes.
func (s *DiskService) exportScan(generation int, id uint32) (*scan.Scan, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	if !idle(sc) {
		return nil, errors.New("wait for the scan to finish before exporting a report")
	}
	if _, ok := sc.Tree.Node(id); !ok {
		return nil, scan.ErrUnknownNode
	}
	return sc, nil
}

// maxTextLines caps "Copy tree as text": a clipboard of a whole drive
// would help nobody.
const maxTextLines = 5000

// maxExportFiles caps the largest files a report lists.
const maxExportFiles = 10000

// writeReport writes the report of the node id of sc in opts.Format.
func (s *DiskService) writeReport(w io.Writer, sc *scan.Scan, id uint32, opts ExportOptions) error {
	prefs := s.store().Get()
	m := scan.ParseMode(opts.Mode)
	units := report.Binary
	if prefs.Display.Units == settings.UnitsDecimal {
		units = report.Decimal
	}
	ro := report.Options{
		Depth:      max(opts.Depth, -1),
		Top:        max(opts.Top, 0),
		Files:      min(max(opts.Files, 0), maxExportFiles),
		Mode:       m,
		HideHidden: !sc.Tree.ShowsHidden(),
	}
	if opts.Format == FormatText {
		ro.Files = 0
	}
	r := report.BuildAt(sc, id, "Moraina "+version, ro)
	switch opts.Format {
	case FormatCSV:
		return report.WriteCSV(w, r, true)
	case FormatText:
		return report.WriteText(w, r, units, maxTextLines)
	}
	x := report.Extras{
		Units:      units,
		Generator:  "Moraina " + version,
		Extensions: sc.Tree.Extensions(id, m),
		Cleanup:    sc.Tree.CleanupWith(id, m, time.Now(), s.cleanupOptions(sc)),
	}
	if info, err := s.Insights(sc.Generation, id, opts.Mode); err == nil {
		x.Insights = info.Result
	}
	if opts.Format == FormatHTML {
		x.Treemap = sc.Tree.Treemap(id, m)
		return report.WriteHTML(w, r, x)
	}
	return report.WriteWorkbook(w, r, x)
}

// reportName is the file name offered for a report of the node id.
func reportName(sc *scan.Scan, id uint32, ext string) string {
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return -1
		}
		return r
	}, filepath.Base(sc.Tree.Path(id)))
	if name == "" || name == "." {
		name = "disk usage"
	}
	return name + " " + time.UnixMilli(takenAt(sc)).Format("2006-01-02") + ext
}
