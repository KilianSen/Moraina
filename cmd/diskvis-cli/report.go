package main

import (
	"math"
	"path/filepath"
	"time"

	"diskvis/internal/scan"
)

// reportOptions select what a report contains.
type reportOptions struct {
	depth   int   // levels below the root to list; < 0 means all
	top     int   // largest children per directory; 0 means all
	minSize int64 // hide entries smaller than this (in mode)
	files   int   // number of largest files to list
	mode    scan.Mode
}

// report is the result of a scan, in the shape every output format uses.
type report struct {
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
	Tree      *entry     `json:"tree"`
	Largest   []fileInfo `json:"largestFiles,omitempty"`
}

// entry is one file or directory of the report tree. An entry with
// Type "more" stands for the children that --top or --min-size left out.
type entry struct {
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
	Children []*entry `json:"children,omitempty"`

	depth int
}

// fileInfo is one of the largest files.
type fileInfo struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Alloc int64  `json:"alloc"`
	MTime int64  `json:"mtime"`
}

func modeName(m scan.Mode) string {
	if m == scan.ModeAlloc {
		return "alloc"
	}
	return "size"
}

func sizeIn(m scan.Mode, size, alloc int64) int64 {
	if m == scan.ModeAlloc {
		return alloc
	}
	return size
}

func percent(part, whole int64) float64 {
	if whole <= 0 {
		return 0
	}
	return math.Round(float64(part)*10000/float64(whole)) / 100
}

// buildReport turns a finished scan into a report.
func buildReport(s *scan.Scan, opts reportOptions) *report {
	p := s.Progress()
	t := s.Tree
	rootItem, _ := t.Node(t.Root.ID)
	root := &entry{
		Name:    t.RootPath,
		Path:    t.RootPath,
		Type:    "dir",
		Size:    rootItem.Size,
		Alloc:   rootItem.Alloc,
		Percent: 100,
		Files:   rootItem.Files,
		Dirs:    rootItem.Dirs,
		Error:   rootItem.Error,
		MTime:   rootItem.MTime,
	}
	addChildren(t, root, rootItem.ID, opts)

	r := &report{
		Version:   version,
		Root:      t.RootPath,
		Mode:      modeName(opts.mode),
		Files:     p.Files,
		Dirs:      p.Dirs,
		Size:      rootItem.Size,
		Alloc:     rootItem.Alloc,
		Errors:    p.Errors,
		ElapsedMs: p.ElapsedMs,
		ScannedAt: time.Now().UTC().Truncate(time.Second),
		Tree:      root,
	}
	if opts.files > 0 {
		for _, f := range t.TopFiles(rootItem.ID, opts.files, opts.mode) {
			r.Largest = append(r.Largest, fileInfo{
				Path: filepath.Join(f.Dir, f.Name), Size: f.Size, Alloc: f.Alloc, MTime: f.MTime,
			})
		}
	}
	return r
}

// addChildren fills in the children of e (the node id) down to opts.depth.
func addChildren(t *scan.Tree, e *entry, id uint32, opts reportOptions) {
	if opts.depth >= 0 && e.depth >= opts.depth {
		return
	}
	parentSize := sizeIn(opts.mode, e.Size, e.Alloc)
	var more *entry
	kids := t.SortedChildren(id, opts.mode)
	for i := range kids {
		k := &kids[i]
		shown := len(e.Children)
		if (opts.top > 0 && shown >= opts.top) || sizeIn(opts.mode, k.Size, k.Alloc) < opts.minSize {
			if more == nil {
				more = &entry{Type: "more", depth: e.depth + 1}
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
		c := &entry{
			Name:    k.Name,
			Path:    filepath.Join(e.Path, k.Name),
			Type:    itemType(k),
			Size:    k.Size,
			Alloc:   k.Alloc,
			Percent: percent(sizeIn(opts.mode, k.Size, k.Alloc), parentSize),
			Files:   k.Files,
			Dirs:    k.Dirs,
			Error:   k.Error,
			MTime:   k.MTime,
			depth:   e.depth + 1,
		}
		if c.Type == "file" {
			c.Files = 1
		}
		e.Children = append(e.Children, c)
		if c.Type == "dir" && k.HasChildren {
			addChildren(t, c, k.ID, opts)
		}
	}
	if more != nil {
		more.Name = plural(more.Count, "more item")
		more.Path = e.Path
		more.Percent = percent(sizeIn(opts.mode, more.Size, more.Alloc), parentSize)
		e.Children = append(e.Children, more)
	}
}

func itemType(it *scan.Item) string {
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

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return thousands(int64(n)) + " " + word + "s"
}

// flatten lists the entries of the tree depth-first, the root first.
func (r *report) flatten() []*entry {
	var out []*entry
	var walk func(e *entry)
	walk = func(e *entry) {
		out = append(out, e)
		for _, c := range e.Children {
			walk(c)
		}
	}
	walk(r.Tree)
	return out
}
