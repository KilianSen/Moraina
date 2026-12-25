package snapshot

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"moraina/internal/scan"
)

// jsonEntry is an entry of the tree moraina-cli scan --json prints.
type jsonEntry struct {
	Name     string       `json:"name"`
	Type     string       `json:"type"` // dir, file, link, mount or more
	Size     int64        `json:"size"`
	Alloc    int64        `json:"alloc"`
	Files    int64        `json:"files"`
	Error    bool         `json:"error"`
	MTime    int64        `json:"mtime"`
	Children []*jsonEntry `json:"children"`
}

// jsonReport is the document moraina-cli scan --json prints.
type jsonReport struct {
	Version   string     `json:"version"`
	Root      string     `json:"root"`
	Files     int64      `json:"files"`
	Dirs      int64      `json:"dirs"`
	Errors    int64      `json:"errors"`
	ElapsedMs int64      `json:"elapsedMs"`
	ScannedAt time.Time  `json:"scannedAt"`
	Tree      *jsonEntry `json:"tree"`
}

// Limits on a JSON report, which is decoded whole before the tree is
// built: about ten times its size in memory. moraina-cli prints a few
// hundred bytes per entry.
const (
	maxJSONBytes   = 256 << 20
	maxJSONRecords = 1 << 22
)

// ImportJSON reads the nested JSON report of moraina-cli scan --json as a
// tree. A report only holds what its --depth, --top and --min-size let
// through: what they left out becomes one item per folder ("12 more items",
// or "Not in the report" for a folder below --depth), so the sizes add up.
// The host is unknown, so file actions stay off for it.
func ImportJSON(r io.Reader) (*scan.Tree, Meta, error) {
	var rep jsonReport
	in := &countingReader{r: io.LimitReader(r, maxJSONBytes+1)}
	if err := json.NewDecoder(bufio.NewReader(in)).Decode(&rep); err != nil {
		if in.n > maxJSONBytes {
			return nil, Meta{}, fmt.Errorf("the JSON report is larger than %d MiB; import a snapshot (.moraina) instead", maxJSONBytes>>20)
		}
		return nil, Meta{}, fmt.Errorf("not a moraina-cli JSON report: %w", err)
	}
	if rep.Root == "" || rep.Tree == nil {
		return nil, Meta{}, errors.New("not a moraina-cli JSON report (no tree; was it made with -flat?)")
	}
	if !IsAbsAnywhere(rep.Root) {
		return nil, Meta{}, fmt.Errorf("not a moraina-cli JSON report: the root %q is not an absolute path", rep.Root)
	}
	var recs []scan.Record
	var tooMany, tooLong bool
	var add func(e *jsonEntry)
	add = func(e *jsonEntry) {
		switch {
		case len(recs) >= maxJSONRecords:
			tooMany = true
			return
		case len(e.Name) > maxName && len(recs) > 0: // the root's name is its path
			tooLong = true
			return
		}
		rec := scan.Record{Name: e.Name, MTime: e.MTime}
		if e.Error {
			rec.Flags |= scan.RecErr
		}
		kids := slices.DeleteFunc(slices.Clone(e.Children), func(k *jsonEntry) bool { return k == nil || k.Name == "" })
		switch e.Type {
		case "dir":
			rec.Flags |= scan.RecDir | scan.RecListed
			if len(kids) == 0 && (e.Size > 0 || e.Files > 0) {
				kids = append(kids, &jsonEntry{Name: "Not in the report", Type: "more", Size: e.Size, Alloc: e.Alloc})
			}
			slices.SortFunc(kids, func(a, b *jsonEntry) int { return scan.NameOrder(a.Name, b.Name) })
			rec.Children = len(kids)
		case "link":
			// Only folders have children in the tree: those of a link or
			// mount point would be taken for its siblings.
			rec.Flags |= scan.RecLink
			kids = nil
		case "mount":
			rec.Flags |= scan.RecDir | scan.RecMount
			kids = nil
		default: // file, more
			rec.Size, rec.Alloc = max(e.Size, 0), max(e.Alloc, 0)
			kids = nil
		}
		recs = append(recs, rec)
		for _, k := range kids {
			if tooMany || tooLong {
				return
			}
			add(k)
		}
	}
	rep.Tree.Type = "dir"
	add(rep.Tree)
	switch {
	case tooMany:
		return nil, Meta{}, fmt.Errorf("the JSON report has more than %d entries; import a snapshot (.moraina) instead", maxJSONRecords)
	case tooLong:
		return nil, Meta{}, fmt.Errorf("not a moraina-cli JSON report: a name is longer than %d bytes", maxName)
	}
	i := 0
	t, err := scan.BuildWith(rep.Root, scan.BuildOptions{WindowsNames: windowsNames(&Meta{RootPath: rep.Root})}, func(rec *scan.Record) error {
		if i >= len(recs) {
			return ErrCorrupt
		}
		*rec = recs[i]
		i++
		return nil
	})
	if err != nil {
		return nil, Meta{}, err
	}
	root, _ := t.Node(t.Root.ID)
	meta := Meta{
		RootPath: rep.Root, TakenAt: rep.ScannedAt.UnixMilli(), ElapsedMs: rep.ElapsedMs,
		Files: rep.Files, Dirs: rep.Dirs, Bytes: root.Size, Alloc: root.Alloc, Errors: rep.Errors,
		Generator: "moraina-cli " + rep.Version + " (JSON report)",
	}
	return t, meta, nil
}

// ImportJSONFile reads a moraina-cli JSON report from path.
func ImportJSONFile(path string) (*scan.Tree, Meta, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the file the user chose
	if err != nil {
		return nil, Meta{}, err
	}
	defer func() { _ = f.Close() }()
	t, meta, err := ImportJSON(f)
	if err != nil {
		return nil, Meta{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return t, meta, nil
}
