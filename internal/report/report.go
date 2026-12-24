// Package report turns a scan into reports: the tree to a chosen depth, the
// largest files and totals, written as CSV, an Excel workbook, an HTML page
// or indented text. The command-line tool and the app share it, so a
// report looks the same whichever made it.
package report

import (
	"math"
	"path/filepath"
	"strconv"
	"time"

	"diskvis/internal/scan"
)

// Options select what a report contains.
type Options struct {
	Depth   int   // levels below the root to list; < 0 means all
	Top     int   // largest children per directory; 0 means all
	MinSize int64 // fold entries smaller than this (in Mode) into "more"
	Files   int   // number of largest files to list
	Mode    scan.Mode
	// HideHidden leaves hidden and system items out of the tree (they still
	// count in their folders' totals, as in the app's views).
	HideHidden bool
}

// Report is the result of a scan, in the shape every output format uses.
// The tree itself is not kept in memory: the writers stream its entries
// from the scan with Walk, so a report of every level of a huge tree stays
// cheap.
type Report struct {
	Version   string     `json:"version"`
	Root      string     `json:"root"`
	Mode      string     `json:"mode"`
	Files     int64      `json:"files"`
	Dirs      int64      `json:"dirs"`
	Size      int64      `json:"size"`
	Alloc     int64      `json:"alloc"`
	Errors    int64      `json:"errors"`
	ElapsedMs int64      `json:"elapsedMs"`
	ScannedAt time.Time  `json:"scannedAt"`
	Tree      *Entry     `json:"tree,omitempty"` // only set when decoding a report
	Largest   []FileInfo `json:"largestFiles,omitempty"`

	tree   *scan.Tree
	rootID uint32
	root   *Entry
	opts   Options
}

// Entry is one file or directory of the report tree. An entry with Type
// "more" stands for the children that Top or MinSize left out.
type Entry struct {
	Name     string   `json:"name"`
	Path     string   `json:"path"`
	Type     string   `json:"type"` // dir, file, link, mount or more
	Size     int64    `json:"size"`
	Alloc    int64    `json:"alloc"`
	Percent  float64  `json:"percent"` // of the parent, in the report's mode
	Files    int64    `json:"files"`
	Dirs     int64    `json:"dirs"`
	Count    int      `json:"count,omitempty"` // entries a "more" entry stands for
	Error    bool     `json:"error,omitempty"` // the directory could not be fully read
	MTime    int64    `json:"mtime,omitempty"`
	Children []*Entry `json:"children,omitempty"` // only set when decoding a report

	// Depth is the entry's level below the report's root (0).
	Depth int `json:"-"`
}

// FileInfo is one of the largest files.
type FileInfo struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Alloc int64  `json:"alloc"`
	MTime int64  `json:"mtime"`
}

// ModeName is the name of m in reports: "size" or "alloc".
func ModeName(m scan.Mode) string {
	if m == scan.ModeAlloc {
		return "alloc"
	}
	return "size"
}

// SizeIn returns size or alloc, whichever m measures.
func SizeIn(m scan.Mode, size, alloc int64) int64 {
	if m == scan.ModeAlloc {
		return alloc
	}
	return size
}

// Percent returns part of whole in percent, rounded to two decimals.
func Percent(part, whole int64) float64 {
	if whole <= 0 {
		return 0
	}
	return math.Round(float64(part)*10000/float64(whole)) / 100
}

// Build turns a scan into a report of the whole tree.
func Build(s *scan.Scan, version string, opts Options) *Report {
	return BuildAt(s, s.Tree.Root.ID, version, opts)
}

// BuildAt turns the subtree of the node id into a report. The file and
// folder counts are those of the subtree; Errors and ElapsedMs are the
// scan's.
func BuildAt(s *scan.Scan, id uint32, version string, opts Options) *Report {
	p := s.Progress()
	t := s.Tree
	rootItem, ok := t.Node(id)
	if !ok {
		rootItem, _ = t.Node(t.Root.ID)
	}
	path := t.Path(rootItem.ID)
	files, dirs := p.Files, p.Dirs
	if rootItem.ID != t.Root.ID {
		files, dirs = rootItem.Files, rootItem.Dirs
	}
	// When the folder was scanned: a saved scan's own time, not today's.
	scanned := s.StartedAt()
	if o := s.Origin(); o != nil && o.TakenAt > 0 {
		scanned = time.UnixMilli(o.TakenAt)
	}
	r := &Report{
		Version:   version,
		Root:      path,
		Mode:      ModeName(opts.Mode),
		Files:     files,
		Dirs:      dirs,
		Size:      rootItem.Size,
		Alloc:     rootItem.Alloc,
		Errors:    p.Errors,
		ElapsedMs: p.ElapsedMs,
		ScannedAt: scanned.UTC().Truncate(time.Second),
		tree:      t,
		rootID:    rootItem.ID,
		opts:      opts,
		root: &Entry{
			Name:    path,
			Path:    path,
			Type:    "dir",
			Size:    rootItem.Size,
			Alloc:   rootItem.Alloc,
			Percent: 100,
			Files:   rootItem.Files,
			Dirs:    rootItem.Dirs,
			Error:   rootItem.Error,
			MTime:   rootItem.MTime,
		},
	}
	if !rootItem.IsDir {
		r.root.Type, r.root.Files = "file", 1
	}
	if opts.Files > 0 {
		for _, f := range t.TopFiles(rootItem.ID, opts.Files, opts.Mode) {
			r.Largest = append(r.Largest, FileInfo{
				Path: filepath.Join(f.Dir, f.Name), Size: f.Size, Alloc: f.Alloc, MTime: f.MTime,
			})
		}
	}
	return r
}

// RootEntry is the report's top entry: the scanned folder.
func (r *Report) RootEntry() *Entry { return r.root }

// RootID is the scan node the report starts at.
func (r *Report) RootID() uint32 { return r.rootID }

// Options returns the options the report was built with.
func (r *Report) Options() Options { return r.opts }

// ScanTree returns the scanned tree the report reads.
func (r *Report) ScanTree() *scan.Tree { return r.tree }

// Visitor receives the entries of a report tree from Walk.
type Visitor struct {
	Enter func(e *Entry) error // before the entry's children
	Leave func(e *Entry) error // after them; may be nil
}

// Walk visits the report tree depth-first, the root first, down to
// Options.Depth. Entries are created as they are visited and not kept, and
// their paths are built from their parent's, so memory use is bounded by
// the depth of the tree rather than its size.
func (r *Report) Walk(v Visitor) error {
	return r.visit(r.root, r.rootID, r.root.Type == "dir", v)
}

func (r *Report) visit(e *Entry, id uint32, hasChildren bool, v Visitor) error {
	if err := v.Enter(e); err != nil {
		return err
	}
	if hasChildren {
		if err := r.visitChildren(e, id, v); err != nil {
			return err
		}
	}
	if v.Leave != nil {
		return v.Leave(e)
	}
	return nil
}

// visitChildren visits the children of e (the node id), folding the ones
// Top and MinSize leave out into one "more" entry at the end.
func (r *Report) visitChildren(e *Entry, id uint32, v Visitor) error {
	opts := r.opts
	if opts.Depth >= 0 && e.Depth >= opts.Depth {
		return nil
	}
	parentSize := SizeIn(opts.Mode, e.Size, e.Alloc)
	var more *Entry
	shown := 0
	kids := r.tree.SortedChildren(id, opts.Mode)
	for i := range kids {
		k := &kids[i]
		if opts.HideHidden && k.Hidden {
			continue
		}
		if (opts.Top > 0 && shown >= opts.Top) || SizeIn(opts.Mode, k.Size, k.Alloc) < opts.MinSize {
			if more == nil {
				more = &Entry{Type: "more", Depth: e.Depth + 1}
			}
			more.Count++
			more.Size += k.Size
			more.Alloc += k.Alloc
			more.Files += k.Files
			more.Dirs += k.Dirs
			if k.IsDir {
				more.Dirs++
			} else if !k.Link {
				more.Files++
			}
			continue
		}
		shown++
		c := &Entry{
			Name:    k.Name,
			Path:    filepath.Join(e.Path, k.Name),
			Type:    ItemType(k),
			Size:    k.Size,
			Alloc:   k.Alloc,
			Percent: Percent(SizeIn(opts.Mode, k.Size, k.Alloc), parentSize),
			Files:   k.Files,
			Dirs:    k.Dirs,
			Error:   k.Error,
			MTime:   k.MTime,
			Depth:   e.Depth + 1,
		}
		if c.Type == "file" {
			c.Files = 1
		}
		if err := r.visit(c, k.ID, c.Type == "dir" && k.HasChildren, v); err != nil {
			return err
		}
	}
	if more != nil {
		more.Name = Plural(more.Count, "more item")
		more.Path = e.Path
		more.Percent = Percent(SizeIn(opts.Mode, more.Size, more.Alloc), parentSize)
		return r.visit(more, 0, false, v)
	}
	return nil
}

// ItemType is the report type of a scan item: link, mount, dir or file.
func ItemType(it *scan.Item) string {
	switch {
	case it.Link:
		return "link"
	case it.Mount:
		return "mount"
	case it.IsDir:
		return "dir"
	default:
		return "file"
	}
}

// Plural writes n with word, adding an s unless n is 1: "3 more items".
func Plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return Thousands(int64(n)) + " " + word + "s"
}

// Thousands formats n with comma separators, e.g. "1,234,567".
func Thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := s[0] == '-'
	if neg {
		s = s[1:]
	}
	b := make([]byte, 0, len(s)+len(s)/3+1)
	if neg {
		b = append(b, '-')
	}
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			b = append(b, ',')
		}
		b = append(b, s[i])
	}
	return string(b)
}
