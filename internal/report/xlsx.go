package report

import (
	"archive/zip"
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A minimal Excel workbook writer: a zip of a few XML parts, one sheet per
// table, strings stored inline. That is all a report needs, and it keeps
// DiskVis free of a spreadsheet library: excelize, the usual choice, brings
// a formula engine, encryption and OLE parsing with their dependencies,
// megabytes of binary for one export.
//
// Cells are typed: numbers are numbers (sizes can be summed and sorted),
// times are dates. Text is written as inline strings, which Excel never
// evaluates, so a file named "=HYPERLINK(...)" is shown as text: unlike
// CSV, no formula defusing is needed.

// CellKind is the type of a cell.
type CellKind int

const (
	// CellText is a string.
	CellText CellKind = iota
	// CellNumber is a number shown as is.
	CellNumber
	// CellPercent is a number shown with two decimals.
	CellPercent
	// CellTime is a unix time in seconds, shown as a date and time; 0 is
	// left empty.
	CellTime
	// CellBool is true or false.
	CellBool
)

// Cell is one cell of a sheet.
type Cell struct {
	Kind CellKind
	Text string
	Num  float64
}

// Text makes a text cell.
func Text(s string) Cell { return Cell{Kind: CellText, Text: s} }

// Num makes a number cell.
func Num(n int64) Cell { return Cell{Kind: CellNumber, Num: float64(n)} }

// Pct makes a percentage cell (a number shown with two decimals).
func Pct(p float64) Cell { return Cell{Kind: CellPercent, Num: p} }

// Time makes a date cell from a unix time; 0 leaves the cell empty.
func Time(unix int64) Cell { return Cell{Kind: CellTime, Num: float64(unix)} }

// Bool makes a true/false cell.
func Bool(b bool) Cell {
	c := Cell{Kind: CellBool}
	if b {
		c.Num = 1
	}
	return c
}

func textCells(s ...string) []Cell {
	out := make([]Cell, len(s))
	for i, v := range s {
		out[i] = Text(v)
	}
	return out
}

// Sheet is a table: a header row and the rows Rows yields. Rows streams,
// so a sheet of a huge tree is never held in memory.
type Sheet struct {
	Name   string
	Header []string
	// Widths are the column widths in characters; missing ones default.
	Widths []float64
	// Rows calls row for every row in order and stops at its first error.
	Rows func(row func([]Cell) error) error
}

// maxSheetRows is Excel's row limit, less the header.
const maxSheetRows = 1<<20 - 1

// maxCellText is the longest string Excel keeps in a cell.
const maxCellText = 32767

// errSheetFull stops a sheet's rows at Excel's limit.
var errSheetFull = errors.New("sheet full")

// WriteXLSX writes the sheets as an Excel workbook (.xlsx). Rows beyond
// Excel's limit of 1,048,576 are left out.
func WriteXLSX(w io.Writer, sheets []Sheet) error {
	z := zip.NewWriter(w)
	part := func(name, body string) error {
		f, err := z.Create(name)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, body)
		return err
	}
	const header = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

	var types, wbSheets, rels strings.Builder
	for i, s := range sheets {
		n := i + 1
		fmt.Fprintf(&types, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, n)
		fmt.Fprintf(&wbSheets, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, xmlText(sheetName(s.Name, i)), n, n)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, n, n)
	}
	styles := len(sheets) + 1
	fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`, styles)

	parts := []struct{ name, body string }{
		{"[Content_Types].xml", header + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
			`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` +
			`<Override PartName="/docProps/app.xml" ContentType="application/vnd.openxmlformats-officedocument.extended-properties+xml"/>` +
			types.String() + `</Types>`},
		{"_rels/.rels", header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
			`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties" Target="docProps/app.xml"/>` +
			`</Relationships>`},
		{"docProps/app.xml", header + `<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Application>DiskVis</Application></Properties>`},
		{"xl/workbook.xml", header + `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
			`<sheets>` + wbSheets.String() + `</sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() + `</Relationships>`},
		// Styles: 0 plain, 1 bold (header), 2 date and time, 3 two decimals, 4 thousands.
		{"xl/styles.xml", header + `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
			`<numFmts count="1"><numFmt numFmtId="164" formatCode="yyyy-mm-dd hh:mm"/></numFmts>` +
			`<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts>` +
			`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
			`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
			`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
			`<cellXfs count="5"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
			`<xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1"/>` +
			`<xf numFmtId="164" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
			`<xf numFmtId="2" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
			`<xf numFmtId="3" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/></cellXfs>` +
			`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>` +
			`</styleSheet>`},
	}
	for _, p := range parts {
		if err := part(p.name, p.body); err != nil {
			return err
		}
	}
	for i, s := range sheets {
		f, err := z.Create(fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1))
		if err != nil {
			return err
		}
		if err := writeSheet(f, s); err != nil {
			return err
		}
	}
	return z.Close()
}

// sheetWriter writes a worksheet's XML. bufio.Writer keeps its first
// error, which Flush returns, so single writes need no checks.
type sheetWriter struct {
	bw  *bufio.Writer
	row int // the next row's number
}

func (w *sheetWriter) str(s string)                 { _, _ = w.bw.WriteString(s) }
func (w *sheetWriter) printf(f string, args ...any) { _, _ = fmt.Fprintf(w.bw, f, args...) }

func writeSheet(out io.Writer, s Sheet) error {
	w := &sheetWriter{bw: bufio.NewWriter(out), row: 1}
	w.str(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
		`<sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews>`)
	if len(s.Header) > 0 {
		w.str(`<cols>`)
		for i := range s.Header {
			width := 14.0
			if i < len(s.Widths) && s.Widths[i] > 0 {
				width = s.Widths[i]
			}
			w.printf(`<col min="%d" max="%d" width="%g" customWidth="1"/>`, i+1, i+1, width)
		}
		w.str(`</cols>`)
	}
	w.str(`<sheetData>`)
	if len(s.Header) > 0 {
		w.writeRow(textCells(s.Header...), 1)
	}
	if s.Rows != nil {
		err := s.Rows(func(cells []Cell) error {
			if w.row > maxSheetRows+1 {
				return errSheetFull
			}
			w.writeRow(cells, 0)
			return nil
		})
		if err != nil && !errors.Is(err, errSheetFull) {
			return err
		}
	}
	w.str(`</sheetData></worksheet>`)
	return w.bw.Flush()
}

// writeRow writes one row; style 1 makes its text bold.
func (w *sheetWriter) writeRow(cells []Cell, style int) {
	w.printf(`<row r="%d">`, w.row)
	for i, c := range cells {
		ref := colName(i) + strconv.Itoa(w.row)
		switch c.Kind {
		case CellText:
			if c.Text == "" {
				continue
			}
			st := ""
			if style != 0 {
				st = fmt.Sprintf(` s="%d"`, style)
			}
			w.printf(`<c r="%s" t="inlineStr"%s><is><t xml:space="preserve">%s</t></is></c>`, ref, st, xmlText(truncateText(c.Text)))
		case CellNumber:
			w.printf(`<c r="%s" s="4"><v>%s</v></c>`, ref, strconv.FormatFloat(c.Num, 'f', -1, 64))
		case CellPercent:
			w.printf(`<c r="%s" s="3"><v>%s</v></c>`, ref, strconv.FormatFloat(c.Num, 'f', -1, 64))
		case CellTime:
			if c.Num > 0 {
				w.printf(`<c r="%s" s="2"><v>%s</v></c>`, ref, strconv.FormatFloat(excelDate(int64(c.Num)), 'f', 6, 64))
			}
		case CellBool:
			w.printf(`<c r="%s" t="b"><v>%d</v></c>`, ref, int(c.Num))
		}
	}
	w.str(`</row>`)
	w.row++
}

// colName is the column letter(s) of the zero-based column i: A, B, …, AA.
func colName(i int) string {
	name := ""
	for i++; i > 0; i = (i - 1) / 26 {
		name = string(rune('A'+(i-1)%26)) + name
	}
	return name
}

// excelDate converts a unix time to an Excel serial date (days since
// 1899-12-30), in local time as Excel shows it.
func excelDate(unix int64) float64 {
	t := time.Unix(unix, 0)
	_, offset := t.Zone()
	return float64(unix+int64(offset))/86400 + 25569
}

// sheetName makes a valid, unique-enough sheet name: at most 31
// characters, none of []:*?/\.
func sheetName(name string, i int) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`[]:*?/\`, r) {
			return '_'
		}
		return r
	}, name)
	if name == "" {
		name = "Sheet" + strconv.Itoa(i+1)
	}
	if utf8.RuneCountInString(name) > 31 {
		name = string([]rune(name)[:31])
	}
	return name
}

func truncateText(s string) string {
	if len(s) <= maxCellText {
		return s
	}
	cut := maxCellText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// xmlText escapes s for XML text and attributes, replacing characters
// XML 1.0 cannot hold at all (most control characters, bytes that are not
// UTF-8) with U+FFFD, so that a strange file name cannot make the
// workbook unreadable.
func xmlText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			b.WriteRune('\uFFFD')
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteRune(r)
		case r < 0x20 || r == 0xFFFE || r == 0xFFFF:
			b.WriteRune('\uFFFD')
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}
