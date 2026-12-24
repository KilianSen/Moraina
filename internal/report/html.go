package report

import (
	_ "embed"
	"errors"
	"html/template"
	"io"
	"path/filepath"
	"strconv"
	"time"

	"moraina/internal/scan"
)

// The HTML report is one self-contained file: inline CSS, an inline SVG
// treemap, no scripts and nothing loaded from elsewhere, so it can be
// mailed, archived or opened offline. Folders collapse with <details>,
// which needs no script. html/template escapes every name and path for
// the context it lands in, and EscapeControl first makes control and
// bidirectional-override characters visible, so a file name can neither
// inject markup nor disguise itself.

//go:embed report.html.tmpl
var htmlTemplate string

// maxHTMLEntries bounds the tree in the page; deeper or smaller entries
// beyond it are left out (and the page says so).
const maxHTMLEntries = 20000

type htmlNode struct {
	*Entry
	Kids []*htmlNode
}

type htmlPage struct {
	R         *Report
	X         Extras
	Tree      *htmlNode
	Entries   int
	Truncated bool
	Treemap   []tmRect
	TMWidth   float64
	TMHeight  float64
	Generated time.Time
	ModeLabel string
	Ext       []scan.ExtStat
	ExtTotal  int64
	MaxExt    int64
}

var page = template.Must(template.New("report").Funcs(template.FuncMap{
	"name":     EscapeControl,
	"count":    Thousands,
	"countInt": func(n int) string { return Thousands(int64(n)) },
	"date": func(unix int64) string {
		if unix <= 0 {
			return ""
		}
		return time.Unix(unix, 0).Format("2006-01-02 15:04")
	},
	"pct": func(p float64) string { return strconv.FormatFloat(p, 'f', 1, 64) + "%" },
	"share": func(part, whole int64) string {
		return strconv.FormatFloat(Percent(part, whole), 'f', 1, 64) + "%"
	},
	"width": func(part, whole int64) string {
		// A CSS width for a bar; html/template accepts plain numbers in
		// style attributes.
		return strconv.FormatFloat(min(Percent(part, whole), 100), 'f', 2, 64) + "%"
	},
	"base": filepath.Base,
	"f1":   func(f float64) string { return strconv.FormatFloat(f, 'f', 1, 64) },
	"limit": func(items []scan.InsightItem, n int) []scan.InsightItem {
		return items[:min(len(items), n)]
	},
	"limitC": func(items []scan.CleanupItem, n int) []scan.CleanupItem {
		return items[:min(len(items), n)]
	},
	"sub":   func(a, b int) int { return a - b },
	"addf":  func(a, b float64) float64 { return a + b },
	"msToS": func(ms int64) float64 { return float64(ms) / 1000 },
	"dir":   filepath.Dir,
	"indent": func(depth int) string {
		return strconv.Itoa(10+depth*16) + "px"
	},
	"node": func(p *htmlPage, n *htmlNode) nodeCtx { return nodeCtx{p, n} },
}).Parse(htmlTemplate))

// nodeCtx is what the recursive "node" template gets: the page (for the
// units and mode) and the entry.
type nodeCtx struct {
	P *htmlPage
	N *htmlNode
}

// WriteHTML writes the report as a self-contained HTML page with the
// extras: summary, treemap, tree, largest files, file types and cleanup.
func WriteHTML(w io.Writer, r *Report, x Extras) error {
	p := &htmlPage{R: r, X: x, Generated: time.Now(), TMWidth: tmWidth, TMHeight: tmHeight, ModeLabel: "size"}
	if r.opts.Mode == scan.ModeAlloc {
		p.ModeLabel = "size on disk"
	}
	// Build the tree to show, bounded by maxHTMLEntries.
	var stack []*htmlNode
	err := r.Walk(Visitor{
		Enter: func(e *Entry) error {
			n := &htmlNode{Entry: e}
			switch {
			case len(stack) == 0:
				p.Tree = n
			case p.Entries >= maxHTMLEntries:
				// Enough for a page: stop walking a huge tree.
				p.Truncated = true
				return errEnough
			default:
				parent := stack[len(stack)-1]
				parent.Kids = append(parent.Kids, n)
			}
			p.Entries++
			stack = append(stack, n)
			return nil
		},
		Leave: func(*Entry) error {
			stack = stack[:len(stack)-1]
			return nil
		},
	})
	if err != nil && !errors.Is(err, errEnough) {
		return err
	}
	p.Treemap = layoutTreemap(x.Treemap, r.Root, x.Units)
	p.Ext = x.Extensions[:min(len(x.Extensions), 30)]
	p.ExtTotal = SizeIn(r.opts.Mode, r.Size, r.Alloc)
	for _, e := range p.Ext {
		p.MaxExt = max(p.MaxExt, SizeIn(r.opts.Mode, e.Size, e.Alloc))
	}
	return page.Execute(w, p)
}

// Size formats a byte count in the report's units; for the template.
func (p *htmlPage) Size(n int64) string { return FormatSize(n, p.X.Units) }

// In returns size or alloc, whichever the report measures; for the template.
func (p *htmlPage) In(size, alloc int64) int64 { return SizeIn(p.R.opts.Mode, size, alloc) }
