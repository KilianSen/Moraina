package report

import (
	"bufio"
	"encoding/csv"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

// CSVHeader is the first row of WriteCSV's output.
var CSVHeader = []string{"section", "depth", "type", "path", "name", "size", "alloc", "percent", "files", "dirs", "count", "error", "mtime"}

// WriteCSV writes one row per tree entry (section "tree") followed by the
// largest files (section "largest"). With bom it starts with a UTF-8 byte
// order mark, which Excel needs to read the file as UTF-8.
//
// Names and paths that start with = + - @ or a tab or carriage return get
// a leading apostrophe, so a spreadsheet shows them as text instead of
// evaluating them as a formula (CSV injection). Tools reading the CSV as
// data should strip one leading apostrophe from those cells.
func WriteCSV(w io.Writer, r *Report, bom bool) error {
	bw := bufio.NewWriter(w)
	if bom {
		if _, err := bw.WriteString("\uFEFF"); err != nil {
			return err
		}
	}
	cw := csv.NewWriter(bw)
	if err := cw.Write(CSVHeader); err != nil {
		return err
	}
	err := r.Walk(Visitor{Enter: func(e *Entry) error {
		return cw.Write([]string{
			"tree", strconv.Itoa(e.Depth), e.Type, CSVText(e.Path), CSVText(e.Name),
			i64(e.Size), i64(e.Alloc), strconv.FormatFloat(e.Percent, 'f', 2, 64),
			i64(e.Files), i64(e.Dirs), strconv.Itoa(e.Count), strconv.FormatBool(e.Error), i64(e.MTime),
		})
	}})
	if err != nil {
		return err
	}
	for _, f := range r.Largest {
		err := cw.Write([]string{
			"largest", "", "file", CSVText(f.Path), CSVText(filepath.Base(f.Path)),
			i64(f.Size), i64(f.Alloc), "", "1", "0", "0", "false", i64(f.MTime),
		})
		if err != nil {
			return err
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return err
	}
	return bw.Flush()
}

// CSVText defuses a cell that a spreadsheet would read as a formula.
func CSVText(s string) string {
	if s != "" && strings.IndexByte("=+-@\t\r", s[0]) >= 0 {
		return "'" + s
	}
	return s
}

func i64(n int64) string { return strconv.FormatInt(n, 10) }
