package report

import (
	"io"
	"path/filepath"
	"strings"

	"moraina/internal/scan"
)

// Extras are what the app's reports add to the tree: the file types, the
// cleanup findings and the treemap. The CLI's reports have none of them.
type Extras struct {
	Units Units
	// Generator names the program and version that made the report.
	Generator  string
	Extensions []scan.ExtStat
	Cleanup    []scan.CleanupGroup
	Insights   *scan.InsightResult
	Treemap    *scan.TMNode
}

// maxExtensionRows caps the file types listed in a report.
const maxExtensionRows = 200

// WriteWorkbook writes the report as an Excel workbook: the tree, the
// largest files, the file types and the cleanup findings, one sheet each.
func WriteWorkbook(w io.Writer, r *Report, x Extras) error {
	sheets := []Sheet{treeSheet(r)}
	if len(r.Largest) > 0 {
		sheets = append(sheets, largestSheet(r))
	}
	if len(x.Extensions) > 0 {
		sheets = append(sheets, typesSheet(r, x.Extensions))
	}
	if len(x.Cleanup) > 0 || (x.Insights != nil && len(x.Insights.Groups) > 0) {
		sheets = append(sheets, cleanupSheet(x))
	}
	return WriteXLSX(w, sheets)
}

func treeSheet(r *Report) Sheet {
	return Sheet{
		Name:   "Tree",
		Header: []string{"Depth", "Type", "Name", "Path", "Size", "On disk", "% of folder", "Files", "Folders", "Modified", "Unreadable"},
		Widths: []float64{7, 8, 36, 70, 16, 16, 11, 12, 10, 17, 11},
		Rows: func(row func([]Cell) error) error {
			return r.Walk(Visitor{Enter: func(e *Entry) error {
				name := strings.Repeat("  ", e.Depth) + e.Name
				return row([]Cell{
					Num(int64(e.Depth)), Text(e.Type), Text(name), Text(e.Path),
					Num(e.Size), Num(e.Alloc), Pct(e.Percent), Num(e.Files), Num(e.Dirs), Time(e.MTime), Bool(e.Error),
				})
			}})
		},
	}
}

func largestSheet(r *Report) Sheet {
	return Sheet{
		Name:   "Largest files",
		Header: []string{"Name", "Folder", "Size", "On disk", "Modified"},
		Widths: []float64{40, 70, 16, 16, 17},
		Rows: func(row func([]Cell) error) error {
			for _, f := range r.Largest {
				if err := row([]Cell{Text(filepath.Base(f.Path)), Text(filepath.Dir(f.Path)), Num(f.Size), Num(f.Alloc), Time(f.MTime)}); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func typesSheet(r *Report, exts []scan.ExtStat) Sheet {
	mode := r.opts.Mode
	return Sheet{
		Name:   "File types",
		Header: []string{"Extension", "Files", "Size", "On disk", "% of total"},
		Widths: []float64{14, 12, 16, 16, 11},
		Rows: func(row func([]Cell) error) error {
			total := SizeIn(mode, r.Size, r.Alloc)
			for _, e := range exts[:min(len(exts), maxExtensionRows)] {
				ext := e.Ext
				if ext == "" {
					ext = "(none)"
				}
				if err := row([]Cell{Text(ext), Num(e.Count), Num(e.Size), Num(e.Alloc), Pct(Percent(SizeIn(mode, e.Size, e.Alloc), total))}); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func cleanupSheet(x Extras) Sheet {
	return Sheet{
		Name:   "Cleanup",
		Header: []string{"Category", "Safety", "Finding", "Path", "Size", "On disk", "Last changed"},
		Widths: []float64{30, 12, 40, 70, 16, 16, 17},
		Rows: func(row func([]Cell) error) error {
			for i := range x.Cleanup {
				g := &x.Cleanup[i]
				for _, it := range g.Items {
					err := row([]Cell{Text(g.Rule.Name), Text(string(g.Rule.Safety)), Text(filepath.Base(it.Path)), Text(it.Path), Num(it.Size), Num(it.Alloc), Time(it.Newest)})
					if err != nil {
						return err
					}
				}
			}
			if x.Insights == nil {
				return nil
			}
			for _, g := range x.Insights.Groups {
				if err := insightRows(g, row); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func insightRows(g scan.InsightGroup, row func([]Cell) error) error {
	safety := string(g.Safety)
	if g.Info {
		safety = "info"
	}
	for i := range g.Findings {
		f := &g.Findings[i]
		path := ""
		if len(f.Items) > 0 {
			path = f.Items[0].Path
		}
		if err := row([]Cell{Text(g.Name), Text(safety), Text(f.Title), Text(path), Num(f.Size), Num(f.Alloc), Time(f.Newest)}); err != nil {
			return err
		}
	}
	return nil
}
