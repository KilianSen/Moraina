package main

import (
	"encoding/csv"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
)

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

// flatReport is the --json --flat document: the tree as a list.
type flatReport struct {
	*report
	Tree    *entry    `json:"tree,omitempty"` // shadows report.Tree, always nil
	Entries []flatRow `json:"entries"`
}

func writeJSON(w io.Writer, r *report, flat bool) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if !flat {
		return enc.Encode(r)
	}
	f := flatReport{report: r}
	for _, e := range r.flatten() {
		f.Entries = append(f.Entries, flatRow{
			Depth: e.depth, Name: e.Name, Path: e.Path, Type: e.Type,
			Size: e.Size, Alloc: e.Alloc, Percent: e.Percent,
			Files: e.Files, Dirs: e.Dirs, Count: e.Count, Error: e.Error, MTime: e.MTime,
		})
	}
	return enc.Encode(f)
}

var csvHeader = []string{"section", "depth", "type", "path", "name", "size", "alloc", "percent", "files", "dirs", "count", "error", "mtime"}

// writeCSV writes one row per tree entry (section "tree") followed by the
// largest files (section "largest").
func writeCSV(w io.Writer, r *report) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(csvHeader); err != nil {
		return err
	}
	for _, e := range r.flatten() {
		err := cw.Write([]string{
			"tree", strconv.Itoa(e.depth), e.Type, e.Path, e.Name,
			i64(e.Size), i64(e.Alloc), strconv.FormatFloat(e.Percent, 'f', 2, 64),
			i64(e.Files), i64(e.Dirs), strconv.Itoa(e.Count), strconv.FormatBool(e.Error), i64(e.MTime),
		})
		if err != nil {
			return err
		}
	}
	for _, f := range r.Largest {
		err := cw.Write([]string{
			"largest", "", "file", f.Path, filepath.Base(f.Path),
			i64(f.Size), i64(f.Alloc), "", "1", "0", "0", "false", i64(f.MTime),
		})
		if err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// writeTable writes the human-readable report: an aligned table of the
// tree, the largest files and a summary line.
func writeTable(w io.Writer, r *report) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	ew := &errWriter{w: tw}
	// The path is the text after the last tab, so it stays left-aligned; the
	// empty column before it keeps it apart from the right-aligned counts.
	ew.printf("SIZE\tON DISK\t%%\tFILES\t\tPATH\n")
	for _, e := range r.flatten() {
		ew.printf("%s\t%s\t%.1f%%\t%s\t\t%s\n",
			humanSize(e.Size), humanSize(e.Alloc), e.Percent, thousands(e.Files), tableName(e))
	}
	if len(r.Largest) > 0 {
		ew.printf("\nSIZE\tON DISK\t\tLARGEST FILES\n")
		for _, f := range r.Largest {
			ew.printf("%s\t%s\t\t%s\n", humanSize(f.Size), humanSize(f.Alloc), f.Path)
		}
	}
	if ew.err != nil {
		return ew.err
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	ew.w = w
	ew.printf("\n%s files, %s folders, %s (on disk %s) in %.1fs",
		thousands(r.Files), thousands(r.Dirs), humanSize(r.Size), humanSize(r.Alloc), float64(r.ElapsedMs)/1000)
	if r.Errors > 0 {
		ew.printf(", %s unreadable folders", thousands(r.Errors))
	}
	ew.printf("\n")
	return ew.err
}

// tableName is the indented name of e for the table's path column.
func tableName(e *entry) string {
	if e.depth == 0 {
		return e.Path
	}
	name := strings.Repeat("  ", e.depth) + e.Name
	switch e.Type {
	case "dir":
		name += string(os.PathSeparator)
	case "link":
		name += "  [link]"
	case "mount":
		name += string(os.PathSeparator) + "  [other filesystem]"
	case "more":
		name = strings.Repeat("  ", e.depth) + "(" + e.Name + ")"
	}
	if e.Error {
		name += "  [unreadable]"
	}
	return name
}

func i64(n int64) string { return strconv.FormatInt(n, 10) }
