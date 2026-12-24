package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// All writers stream: entries go out as report.Walk produces them, through
// a buffered writer, so the whole tree is never held in memory.
//
// Names are bytes on Linux and need not be valid UTF-8. JSON cannot carry
// such bytes, so encoding/json replaces them with U+FFFD; CSV writes them
// unchanged and the table shows them as \xNN escapes.

// flatRow is one line of the flat JSON list.
type flatRow struct {
	Depth   int     `json:"depth"`
	Name    string  `json:"name"`
	Path    string  `json:"path"`
	Type    string  `json:"type"`
	Size    int64   `json:"size"`
	Alloc   int64   `json:"alloc"`
	Percent float64 `json:"percent"`
	Files   int64   `json:"files"`
	Dirs    int64   `json:"dirs"`
	Count   int     `json:"count,omitempty"`
	Error   bool    `json:"error,omitempty"`
	MTime   int64   `json:"mtime,omitempty"`
}

// writeJSON writes the report as one indented JSON document: the totals,
// then the tree nested in "tree" and the "largestFiles", or with flat the
// largest files and the tree as a depth-first "entries" list.
func writeJSON(w io.Writer, r *report, flat bool) error {
	bw := bufio.NewWriter(w)
	jw := &jsonWriter{w: bw}
	head := *r
	head.Tree = nil
	if !flat {
		head.Largest = nil
	}
	jw.open(&head, "")
	if flat {
		jw.write(",\n  \"entries\": [")
		n := 0
		err := r.Walk(visitor{Enter: func(e *entry) error {
			if n > 0 {
				jw.write(",")
			}
			n++
			jw.write("\n    ")
			jw.value(flatRow{
				Depth: e.Depth, Name: e.Name, Path: e.Path, Type: e.Type,
				Size: e.Size, Alloc: e.Alloc, Percent: e.Percent,
				Files: e.Files, Dirs: e.Dirs, Count: e.Count, Error: e.Error, MTime: e.MTime,
			}, "    ")
			return jw.err
		}})
		if err != nil {
			return err
		}
		jw.write("\n  ]")
	} else {
		jw.write(",\n  \"tree\": ")
		if err := r.Walk(jw.treeVisitor()); err != nil {
			return err
		}
		if len(r.Largest) > 0 {
			jw.write(",\n  \"largestFiles\": ")
			jw.value(r.Largest, "  ")
		}
	}
	jw.write("\n}\n")
	if jw.err != nil {
		return jw.err
	}
	return bw.Flush()
}

// jsonWriter writes indented JSON piece by piece and remembers the first
// error.
type jsonWriter struct {
	w   *bufio.Writer
	err error
	// children[d] tells whether the open tree entry at depth d has
	// started its "children" array.
	children []bool
}

func (j *jsonWriter) write(s string) {
	if j.err == nil {
		_, j.err = j.w.WriteString(s)
	}
}

// value writes v indented as if it were nested at prefix.
func (j *jsonWriter) value(v any, prefix string) {
	if j.err != nil {
		return
	}
	b, err := json.MarshalIndent(v, prefix, "  ")
	if err != nil {
		j.err = err
		return
	}
	_, j.err = j.w.Write(b)
}

// open writes the struct v indented at prefix without its closing brace,
// so that more fields can follow; close with "\n" + prefix + "}".
func (j *jsonWriter) open(v any, prefix string) {
	if j.err != nil {
		return
	}
	b, err := json.MarshalIndent(v, prefix, "  ")
	if err != nil {
		j.err = err
		return
	}
	closing := []byte("\n" + prefix + "}")
	if !bytes.HasSuffix(b, closing) {
		j.err = fmt.Errorf("json: cannot extend %T", v)
		return
	}
	_, j.err = j.w.Write(b[:len(b)-len(closing)])
}

// treePrefix is the indentation of a tree entry at depth d: the root is
// the value of the report's "tree" field, and children are elements of
// their parent's "children" array.
func treePrefix(depth int) string {
	return "  " + strings.Repeat("    ", depth)
}

// treeVisitor writes the walked entries as nested objects, the same JSON
// encoding/json would produce for the tree with "children" arrays.
func (j *jsonWriter) treeVisitor() visitor {
	return visitor{
		Enter: func(e *entry) error {
			prefix := treePrefix(e.Depth)
			if e.Depth > 0 {
				parent := e.Depth - 1
				if j.children[parent] {
					j.write(",\n" + prefix)
				} else {
					j.write(",\n" + treePrefix(parent) + "  \"children\": [\n" + prefix)
					j.children[parent] = true
				}
			}
			j.open(e, prefix)
			j.children = append(j.children[:e.Depth], false)
			return j.err
		},
		Leave: func(e *entry) error {
			prefix := treePrefix(e.Depth)
			if j.children[e.Depth] {
				j.write("\n" + prefix + "  ]")
			}
			j.write("\n" + prefix + "}")
			return j.err
		},
	}
}

// sizeWidth is the widest humanSize, "1023.9 GB".
const sizeWidth = 9

// writeTable writes the human-readable report: an aligned table of the
// tree, the largest files and a summary line. The columns have fixed
// widths, so rows can be written as they are produced.
func writeTable(w io.Writer, r *report) error {
	bw := bufio.NewWriter(w)
	ew := &errWriter{w: bw}
	// Every entry's file count is part of the root's.
	filesWidth := max(len("FILES"), len(thousands(r.RootEntry().Files)))
	row := func(size, alloc, pct, files, path string) {
		ew.printf("%*s  %*s  %6s  %*s   %s\n", sizeWidth, size, sizeWidth, alloc, pct, filesWidth, files, path)
	}
	row("SIZE", "ON DISK", "%", "FILES", "PATH")
	err := r.Walk(visitor{Enter: func(e *entry) error {
		row(humanSize(e.Size), humanSize(e.Alloc), fmt.Sprintf("%.1f%%", e.Percent), thousands(e.Files), tableName(e))
		return ew.err
	}})
	if err != nil {
		return err
	}
	if len(r.Largest) > 0 {
		ew.printf("\n%*s  %*s   %s\n", sizeWidth, "SIZE", sizeWidth, "ON DISK", "LARGEST FILES")
		for _, f := range r.Largest {
			ew.printf("%*s  %*s   %s\n", sizeWidth, humanSize(f.Size), sizeWidth, humanSize(f.Alloc), escapeControl(f.Path))
		}
	}
	ew.printf("\n%s files, %s folders, %s (on disk %s) in %.1fs",
		thousands(r.Files), thousands(r.Dirs), humanSize(r.Size), humanSize(r.Alloc), float64(r.ElapsedMs)/1000)
	if r.Errors > 0 {
		ew.printf(", %s unreadable folders", thousands(r.Errors))
	}
	ew.printf("\n")
	if ew.err != nil {
		return ew.err
	}
	return bw.Flush()
}

// tableName is the indented name of e for the table's path column.
func tableName(e *entry) string {
	if e.Depth == 0 {
		return escapeControl(e.Path)
	}
	indent := strings.Repeat("  ", e.Depth)
	name := indent + escapeControl(e.Name)
	switch e.Type {
	case "dir":
		name += string(os.PathSeparator)
	case "link":
		name += "  [link]"
	case "mount":
		name += string(os.PathSeparator) + "  [other filesystem]"
	case "more":
		name = indent + "(" + e.Name + ")"
	}
	if e.Error {
		name += "  [unreadable]"
	}
	return name
}
