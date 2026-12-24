package main

import (
	"io"

	rpt "moraina/internal/report"
	"moraina/internal/scan"
)

// The report's shape and its tree walk live in internal/report, which the
// app's export shares; these names keep the writers here short.
type (
	report        = rpt.Report
	reportOptions = rpt.Options
	entry         = rpt.Entry
	visitor       = rpt.Visitor
)

// buildReport turns a finished scan into a report.
func buildReport(s *scan.Scan, opts reportOptions) *report {
	return rpt.Build(s, currentVersion(), opts)
}

// writeCSV writes the report as CSV (see rpt.WriteCSV: formulas are
// defused, and bom starts the file with a byte order mark for Excel).
func writeCSV(w io.Writer, r *report, bom bool) error { return rpt.WriteCSV(w, r, bom) }

// escapeControl makes s safe to print on a terminal (rpt.EscapeControl).
func escapeControl(s string) string { return rpt.EscapeControl(s) }

// csvHeader is the first row of the CSV output.
var csvHeader = rpt.CSVHeader
