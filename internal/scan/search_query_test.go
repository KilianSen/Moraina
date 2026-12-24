package scan

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"moraina/internal/patterns"
)

var testRules = []patterns.Rule{
	{Tag: 1, ID: "node-modules", Name: "node_modules", Safety: patterns.Rebuildable},
	{Tag: 2, ID: "npm-cache", Name: "npm cache", Safety: patterns.Safe},
	{Tag: 3, ID: "installers", Name: "Installers", Safety: patterns.Review},
}

var testNow = time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

func TestTokenize(t *testing.T) {
	got := tokenize(`  *.iso  path:"Program Files" -"a b"  é `)
	want := []token{{"*.iso", 2, 7}, {"path:Program Files", 9, 29}, {"-a b", 30, 36}, {"é", 38, 40}}
	if len(got) != len(want) {
		t.Fatalf("tokenize = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("token %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestParseQueryTerms(t *testing.T) {
	for _, c := range []struct {
		q, key, label string
		negated       bool
	}{
		{"report", "name", "Name contains “report”", false},
		{"-report", "name", "not Name contains “report”", true},
		{"*.iso", "name", "Name is *.iso", false},
		{`re:^img_\d+$`, "name", `Name matches /^img_\d+$/`, false},
		{"name:foo*", "name", "Name is foo*", false},
		{"is:file", "kind", "Files", false},
		{"is:folders", "kind", "Folders", false},
		{"type:dir", "kind", "Folders", false},
		{"type:videos", "type", "Type video", false},
		{"type:iso", "type", "Type disk-image", false},
		{"is:tagged", "rule", "Any cleanup rule", false},
		{"is:empty", "type", "Empty", false},
		{"ext:.iso,IMG", "ext", ".iso, .img", false},
		{"size>1GB", "size", "Size > 1 GiB", false},
		{"size>=1.5g", "size", "Size ≥ 1.5 GiB", false},
		{"size:>500MB", "size", "Size > 500 MiB", false},
		{"size:1MB..2MB", "size", "Size 1 MiB–2 MiB", false},
		{"size:10k", "size", "Size ≥ 10 KiB", false},
		{"modified<2025-01-01", "modified", "Modified before 2025-01-01", false},
		{"mtime>2025-06", "modified", "Modified after 2025-06", false},
		{"date:2024", "modified", "Modified in 2024", false},
		{"before:2025", "modified", "Modified before 2025", false},
		{"age>1y", "modified", "Older than 1y", false},
		{"older:6mo", "modified", "Older than 6mo", false},
		{"newer:30d", "modified", "Newer than 30d", false},
		{"modified<1y", "modified", "Modified before 1y", false},
		{"rule:node-modules", "rule", "Rule node_modules", false},
		{"rule:npm", "rule", "Rule npm cache", false},
		{"tag:any", "rule", "Any cleanup rule", false},
		{"rule:none", "rule", "No cleanup rule", false},
		{"safety:Safe", "safety", "Safety safe", false},
		{"path:src/lib", "path", "Path contains “src/lib”", false},
		{"in:Downloads", "in", "In folder “Downloads”", false},
		{"-in:node_modules", "in", "not In folder “node_modules”", true},
		{"foo:bar", "name", "Name contains “foo:bar”", false},
		{"-", "name", "Name contains “-”", false},
	} {
		q, err := ParseQuery(c.q, testNow, testRules)
		if err != nil {
			t.Errorf("ParseQuery(%q): %v", c.q, err)
			continue
		}
		if len(q.Terms) != 1 {
			t.Errorf("ParseQuery(%q) = %d terms, want 1", c.q, len(q.Terms))
			continue
		}
		term := q.Terms[0]
		if term.Key != c.key || term.Label != c.label || term.Negated != c.negated {
			t.Errorf("ParseQuery(%q) = %+v, want key %q label %q negated %v", c.q, term, c.key, c.label, c.negated)
		}
	}
}

func TestParseQueryErrors(t *testing.T) {
	for _, c := range []struct {
		q, msg     string
		start, end int
	}{
		{"ok re:(", "invalid regular expression", 3, 7},
		{"size>lots", "invalid size", 0, 9},
		{"size>1XB", "invalid size unit", 0, 8},
		{"is:bogus", "unknown is:bogus", 0, 8},
		{"type:pdfs", "unknown type:pdfs", 0, 9},
		{"modified<yesterday", "invalid date", 0, 18},
		{"age>3 x", "invalid age unit", 0, 5},
		{"rule:nothing", "no cleanup rule", 0, 12},
		{"safety:maybe", "unknown safety", 0, 12},
		{"[ab", "unclosed [", 0, 3},
		{"ext:", "ext: needs", 0, 4},
		{"éé size>x", "invalid size", 3, 9}, // UTF-16 offsets
	} {
		_, err := ParseQuery(c.q, testNow, testRules)
		var qe *QueryError
		if !errors.As(err, &qe) {
			t.Errorf("ParseQuery(%q) error = %v, want a QueryError", c.q, err)
			continue
		}
		if !strings.Contains(qe.Msg, c.msg) || qe.Start != c.start || qe.End != c.end {
			t.Errorf("ParseQuery(%q) = %q at %d-%d, want %q at %d-%d", c.q, qe.Msg, qe.Start, qe.End, c.msg, c.start, c.end)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{
		"0": 0, "4096": 4096, "1k": 1024, "1KB": 1024, "1 KiB": 1024, "1.5GB": 3 << 29,
		"2m": 2 << 20, "1t": 1 << 40, "10b": 10, "1,5 MB": 3 << 19,
	} {
		got, err := ParseSize(in)
		if err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "GB", "-1", "1ZB", "1kk", "8192PB", "9223372036854775807", "99999999999999999999"} {
		if _, err := ParseSize(in); err == nil {
			t.Errorf("ParseSize(%q) succeeded", in)
		}
	}
}

// FuzzParseQuery checks that no query makes the parser panic, and that a
// parsed one can be run on a tree.
func FuzzParseQuery(f *testing.F) {
	for _, q := range []string{
		"", "*.iso", "size:>1.5GB modified:<30d", `name:"a b" -ext:tmp,log`, "re:^a.*z$ type:dir",
		"in:/x/y depth:<3", "is:hidden rule:node_modules", "size:8192PB", "modified:2024-01-01..2024-02-01",
		"(", `"unterminated`, "size:", "re:[", "-", "ext:,",
	} {
		f.Add(q)
	}
	tr := newTree(filepath.Join(string(filepath.Separator), "r"))
	a := newNode("a.iso", tr.Root, 1.7e9)
	a.size.Store(1 << 30)
	d := newNode("node_modules", tr.Root, 1.6e9)
	d.setFlag(flagDir)
	tr.attach(tr.Root, []*Node{a, d})
	now := time.Unix(1.8e9, 0)
	f.Fuzz(func(t *testing.T, q string) {
		parsed, err := ParseQuery(q, now, tr.Rules())
		if err != nil {
			return
		}
		if parsed == nil {
			t.Fatal("nil query without an error")
		}
		if _, err := tr.Search(t.Context(), SearchRequest{Query: q}, now); err != nil {
			t.Fatal(err)
		}
	})
}

func TestGlob(t *testing.T) {
	for _, c := range []struct {
		pat, name string
		want      bool
	}{
		{"*.iso", "Win11.ISO", true},
		{"*.iso", "iso", false},
		{"*.iso", "a.iso.part", false},
		{"IMG_????.jpg", "img_1234.JPG", true},
		{"IMG_????.jpg", "IMG_123.jpg", false},
		{"a*b*c", "aXXbYYc", true},
		{"a*b*c", "aXXbYY", false},
		{"*", "", true},
		{"?", "é", true},
		{"[a-c]*", "Banana", true},
		{"[!a-c]*", "banana", false},
		{"[]]x", "]x", true},
		{"*ü*", "MÜNCHEN", true},
		{"rÉsumÉ*", "résumé.pdf", true},
		{"file[0-9].txt", "file7.txt", true},
		{"file[0-9].txt", "filex.txt", false},
	} {
		g, err := compileGlob(c.pat)
		if err != nil {
			t.Fatal(err)
		}
		if got := g.match(c.name); got != c.want {
			t.Errorf("glob %q on %q = %v, want %v", c.pat, c.name, got, c.want)
		}
	}
}

func TestFolder(t *testing.T) {
	for _, c := range []struct {
		needle, s string
		want      bool
	}{
		{"report", "Q3 REPORT.pdf", true},
		{"rep", "re", false},
		{"", "x", true},
		{"äpfel", "ÄPFEL.txt", true},
		{"äpfel", "apfel.txt", false},
		{"x", "ÄPFEL", false},
	} {
		if got := newSubstring(c.needle).in(c.s); got != c.want {
			t.Errorf("%q in %q = %v, want %v", c.needle, c.s, got, c.want)
		}
	}
}

func TestRequiredLiteral(t *testing.T) {
	for in, want := range map[string]string{
		`^img_\d+\.jpg$`: "img_",
		`name_1+\.go$`:   "name_",
		`a|b`:            "",
		`(foo)bar\d`:     "foo",
		`[`:              "",
	} {
		if got := requiredLiteral(in); got != want {
			t.Errorf("requiredLiteral(%q) = %q, want %q", in, got, want)
		}
	}
}
