package report

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"moraina/internal/scan"
)

// rec is a node for treeOf: a file with a size, or a folder with children.
type rec struct {
	name   string
	size   int64
	dir    bool
	hidden bool
	kids   []rec
}

func file(name string, size int64) rec { return rec{name: name, size: size} }
func dir(name string, kids ...rec) rec { return rec{name: name, dir: true, kids: kids} }

// hidden marks r hidden (a hidden or system item).
func hidden(r rec) rec { r.hidden = true; return r }

// scanOf builds a finished scan in memory, the way a saved scan is read
// back, so that names Windows would refuse on disk can be tested.
func scanOf(t *testing.T, kids ...rec) *scan.Scan {
	t.Helper()
	var flat []scan.Record
	var add func(r rec)
	add = func(r rec) {
		x := scan.Record{Name: r.name, Size: r.size, Alloc: r.size, MTime: 1_700_000_000}
		if r.dir {
			x.Flags = scan.RecDir | scan.RecListed
			x.Children = len(r.kids)
		}
		if r.hidden {
			x.Flags |= scan.RecHidden
		}
		flat = append(flat, x)
		kids := slices.Clone(r.kids)
		slices.SortFunc(kids, func(a, b rec) int { return scan.NameOrder(a.name, b.name) })
		for _, k := range kids {
			add(k)
		}
	}
	add(dir("", kids...))
	i := 0
	tree, err := scan.Build(filepath.Join(t.TempDir(), "root"), func(r *scan.Record) error {
		if i >= len(flat) {
			return io.ErrUnexpectedEOF
		}
		*r = flat[i]
		i++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return scan.Loaded(tree, 1, scan.Progress{Files: 5, Dirs: 2}, nil, nil)
}

const (
	evilScript  = `<script>alert(1)<script>.txt` // a name cannot hold "/"
	evilQuote   = `a"b'c&d<e>.txt`
	evilBidi    = "invoice\u202Efdp.exe"
	evilFormula = "=HYPERLINK(\"x\",\"y\").csv"
)

func evilScan(t *testing.T) *scan.Scan {
	return scanOf(t,
		dir(`<img src=x onerror=alert(1)>`,
			file(evilScript, 3000),
			file(evilQuote, 2000),
		),
		file(evilBidi, 1500),
		file(evilFormula, 1000),
		file("plain.bin", 500),
	)
}

func TestHTMLEscapesNames(t *testing.T) {
	s := evilScan(t)
	r := BuildAt(s, s.Tree.Root.ID, "test", Options{Depth: -1, Files: 10})
	x := Extras{
		Units:      Binary,
		Generator:  `Moraina "test" <b>`,
		Extensions: s.Tree.Extensions(s.Tree.Root.ID, scan.ModeSize),
		Treemap:    s.Tree.Treemap(s.Tree.Root.ID, scan.ModeSize),
	}
	var buf bytes.Buffer
	if err := WriteHTML(&buf, r, x); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, bad := range []string{"<script", "<img", "\u202E", `"test" <b>`, "ZgotmplZ"} {
		if strings.Contains(out, bad) {
			t.Errorf("the page contains %q", bad)
		}
	}
	for _, want := range []string{
		"&lt;script&gt;alert(1)&lt;script&gt;.txt",
		"a&#34;b&#39;c&amp;d&lt;e&gt;.txt",
		`invoice\u202efdp.exe`,
		"=HYPERLINK(&#34;x&#34;,&#34;y&#34;).csv",
		"Moraina &#34;test&#34; &lt;b&gt;",
		"<svg class=\"tm\"",
		"prefers-color-scheme: dark",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	// Self-contained: nothing is loaded from elsewhere.
	for _, ext := range []string{"src=\"http", "href=\"http", "@import", "url(", "<link", "<script"} {
		if strings.Contains(out, ext) {
			t.Errorf("the page loads something: %q", ext)
		}
	}
}

func TestCSV(t *testing.T) {
	s := evilScan(t)
	r := BuildAt(s, s.Tree.Root.ID, "test", Options{Depth: -1, Files: 2})
	var buf bytes.Buffer
	if err := WriteCSV(&buf, r, true); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("\uFEFF")) {
		t.Fatal("no BOM")
	}
	rows, err := csv.NewReader(bytes.NewReader(buf.Bytes()[3:])).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rows[0], CSVHeader) {
		t.Fatalf("header = %v", rows[0])
	}
	found := false
	for _, row := range rows[1:] {
		if row[0] == "tree" && strings.Contains(row[4], "HYPERLINK") {
			found = true
			if !strings.HasPrefix(row[4], "'=") || !strings.HasPrefix(filepath.Base(row[3]), "=") {
				// The path starts with the root, not "=": only the name is defused.
				t.Errorf("formula not defused: name %q path %q", row[4], row[3])
			}
		}
	}
	if !found {
		t.Fatal("formula row missing")
	}
}

func TestText(t *testing.T) {
	s := evilScan(t)
	r := BuildAt(s, s.Tree.Root.ID, "test", Options{Depth: 1, Mode: scan.ModeSize})
	var buf bytes.Buffer
	if err := WriteText(&buf, r, Decimal, 0); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("%d lines:\n%s", len(lines), buf.String())
	}
	if !strings.HasPrefix(lines[1], "  <img src=x onerror=alert(1)>/  5.00 kB  ") || !strings.Contains(lines[1], "2 files") {
		t.Errorf("line 1 = %q", lines[1])
	}
	if !strings.Contains(buf.String(), `invoice\u202efdp.exe  1.50 kB`) {
		t.Errorf("bidi override not escaped:\n%s", buf.String())
	}
}

func TestHideHidden(t *testing.T) {
	s := scanOf(t,
		file("seen.txt", 100),
		hidden(file("desktop.ini", 10)),
		hidden(dir(".git", file("pack", 1000))),
		dir("src", file("a.go", 50), hidden(file(".swp", 5))),
	)
	names := func(o Options) []string {
		var out []string
		r := BuildAt(s, s.Tree.Root.ID, "test", o)
		if err := r.Walk(Visitor{Enter: func(e *Entry) error { out = append(out, e.Name); return nil }}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	all := names(Options{Depth: -1})
	if len(all) != 8 {
		t.Fatalf("without hiding: %v, want 8 entries", all)
	}
	shown := names(Options{Depth: -1, HideHidden: true})
	for _, n := range shown {
		if n == "desktop.ini" || n == ".git" || n == "pack" || n == ".swp" {
			t.Errorf("hidden entry %q listed", n)
		}
	}
	if len(shown) != 4 { // the root, seen.txt, src, a.go
		t.Errorf("with hiding: %v, want 4 entries", shown)
	}
	// Hidden items still count in their folders' totals.
	if r := BuildAt(s, s.Tree.Root.ID, "test", Options{Depth: -1, HideHidden: true}); r.root.Size != 1165 {
		t.Errorf("root size %d, want 1165", r.root.Size)
	}
}

func TestFormatSize(t *testing.T) {
	cases := []struct {
		n    int64
		u    Units
		want string
	}{
		{0, Binary, "0 B"},
		{1023, Binary, "1023 B"},
		{1024, Binary, "1.00 KiB"},
		{1536, Binary, "1.50 KiB"},
		{1_048_051, Binary, "1023 KiB"},
		{1_048_575, Binary, "1.00 MiB"}, // 1023.999 KiB rounds into the next unit
		{999_999, Decimal, "1.00 MB"},
		{123_456_789, Decimal, "123 MB"},
		{12_345_678, Decimal, "12.3 MB"},
		{-2048, Binary, "-2.00 KiB"},
	}
	for _, c := range cases {
		if got := FormatSize(c.n, c.u); got != c.want {
			t.Errorf("FormatSize(%d, %s) = %q, want %q", c.n, c.u, got, c.want)
		}
	}
}

func TestWorkbook(t *testing.T) {
	s := evilScan(t)
	r := BuildAt(s, s.Tree.Root.ID, "test", Options{Depth: -1, Files: 3})
	x := Extras{Extensions: s.Tree.Extensions(s.Tree.Root.ID, scan.ModeSize)}
	var buf bytes.Buffer
	if err := WriteWorkbook(&buf, r, x); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(z.File))
	var sheet1 string
	for _, f := range z.File {
		names = append(names, f.Name)
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		// Every part must be well-formed XML.
		d := xml.NewDecoder(bytes.NewReader(body))
		for {
			if _, err := d.Token(); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", f.Name, err)
			}
		}
		if f.Name == "xl/worksheets/sheet1.xml" {
			sheet1 = string(body)
		}
	}
	for _, want := range []string{"[Content_Types].xml", "xl/workbook.xml", "xl/styles.xml", "xl/worksheets/sheet3.xml"} {
		if !slices.Contains(names, want) {
			t.Errorf("no part %s in %v", want, names)
		}
	}
	if !strings.Contains(sheet1, `t="inlineStr"><is><t xml:space="preserve">  =HYPERLINK(&quot;x&quot;,&quot;y&quot;).csv</t>`) {
		t.Errorf("formula name not stored as inline text:\n%s", sheet1)
	}
	if strings.Contains(sheet1, "<f>") {
		t.Error("a formula cell was written")
	}
}

func TestXMLText(t *testing.T) {
	if got := xmlText("a\x00b\x1fc\td<&>\"\xff"); got != "a\uFFFDb\uFFFDc\td&lt;&amp;&gt;&quot;\uFFFD" {
		t.Errorf("xmlText = %q", got)
	}
	if got := colName(0) + colName(25) + colName(26) + colName(701) + colName(702); got != "AZAAZZAAA" {
		t.Errorf("colName = %q", got)
	}
	if d := excelDate(0); math.Abs(d-25569) > 1 {
		t.Errorf("excelDate(0) = %v", d)
	}
}

func TestSquarify(t *testing.T) {
	vals := []float64{6, 6, 4, 3, 2, 2, 1}
	boxes := squarify(vals, 0, 0, 600, 400)
	var area float64
	for i, b := range boxes {
		if b[0] < -1e-9 || b[1] < -1e-9 || b[0]+b[2] > 600+1e-6 || b[1]+b[3] > 400+1e-6 {
			t.Fatalf("box %d %v outside", i, b)
		}
		want := vals[i] / 24 * 600 * 400
		if math.Abs(b[2]*b[3]-want) > 1e-6 {
			t.Fatalf("box %d area %v, want %v", i, b[2]*b[3], want)
		}
		area += b[2] * b[3]
		if ratio := max(b[2]/b[3], b[3]/b[2]); ratio > 4 {
			t.Errorf("box %d aspect %.1f", i, ratio)
		}
	}
	if math.Abs(area-600*400) > 1e-6 {
		t.Fatalf("total area %v", area)
	}
}

func TestTreemapBounded(t *testing.T) {
	kids := make([]rec, 0, 3000)
	for i := range 3000 {
		kids = append(kids, file(strings.Repeat("x", i%7+1)+string(rune('a'+i%26))+time.Duration(i).String(), int64(1000+i)))
	}
	s := scanOf(t, dir("many", kids...))
	rects := layoutTreemap(s.Tree.Treemap(s.Tree.Root.ID, scan.ModeSize), "root", Binary)
	if len(rects) == 0 || len(rects) > tmMaxRects {
		t.Fatalf("%d rects", len(rects))
	}
	for _, r := range rects {
		if r.X < 0 || r.Y < 0 || r.X+r.W > tmWidth+0.01 || r.Y+r.H > tmHeight+0.01 {
			t.Fatalf("rect outside: %+v", r)
		}
	}
}

func TestTextLimit(t *testing.T) {
	s := evilScan(t)
	r := BuildAt(s, s.Tree.Root.ID, "test", Options{Depth: -1})
	var buf bytes.Buffer
	if err := WriteText(&buf, r, Binary, 3); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 4 || lines[3] != "… cut off after 3 lines" {
		t.Fatalf("lines = %q", lines)
	}
}

// A report of a saved scan gives the time it was scanned, not today's.
func TestScannedAt(t *testing.T) {
	sc := scanOf(t, file("a.bin", 10))
	taken := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	saved := scan.Loaded(sc.Tree, 2, sc.Progress(), nil, &scan.Origin{TakenAt: taken.UnixMilli()})
	r := BuildAt(saved, saved.Tree.Root.ID, "test", Options{Depth: -1})
	if !r.ScannedAt.Equal(taken) {
		t.Errorf("ScannedAt = %v, want %v", r.ScannedAt, taken)
	}
	var buf bytes.Buffer
	if err := WriteHTML(&buf, r, Extras{}); err != nil {
		t.Fatal(err)
	}
	if want := "Scanned " + taken.Local().Format("2006-01-02 15:04"); !strings.Contains(buf.String(), want) {
		t.Errorf("the page does not say %q", want)
	}
}
