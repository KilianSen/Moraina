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

	"diskvis/internal/scan"
)

// jsonEntry is an entry of the tree diskvis-cli scan --json prints.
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

// jsonReport is the document diskvis-cli scan --json prints.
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

// ImportJSON reads the nested JSON report of diskvis-cli scan --json as a
// tree. A report only holds what its --depth, --top and --min-size let
// through: what they left out becomes one item per folder ("12 more items",
// or "Not in the report" for a folder below --depth), so the sizes add up.
// The host is unknown, so file actions stay off for it.
func ImportJSON(r io.Reader) (*scan.Tree, Meta, error) {
	var rep jsonReport
	if err := json.NewDecoder(bufio.NewReader(r)).Decode(&rep); err != nil {
		return nil, Meta{}, fmt.Errorf("not a diskvis-cli JSON report: %w", err)
	}
	if rep.Root == "" || rep.Tree == nil {
		return nil, Meta{}, errors.New("not a diskvis-cli JSON report (no tree; was it made with -flat?)")
	}
	if !IsAbsAnywhere(rep.Root) {
		return nil, Meta{}, fmt.Errorf("not a diskvis-cli JSON report: the root %q is not an absolute path", rep.Root)
	}
	var recs []scan.Record
	var add func(e *jsonEntry)
	add = func(e *jsonEntry) {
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
			rec.Flags |= scan.RecLink
		case "mount":
			rec.Flags |= scan.RecDir | scan.RecMount
		default: // file, more
			rec.Size, rec.Alloc = max(e.Size, 0), max(e.Alloc, 0)
			kids = nil
		}
		recs = append(recs, rec)
		for _, k := range kids {
			add(k)
		}
	}
	rep.Tree.Type = "dir"
	add(rep.Tree)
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
		Generator: "diskvis-cli " + rep.Version + " (JSON report)",
	}
	return t, meta, nil
}

// ImportJSONFile reads a diskvis-cli JSON report from path.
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
