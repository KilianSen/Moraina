package scan

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// specNode is a directory or file of a tree written down for a test.
type specNode struct {
	name string
	size int64 // files
	dir  bool
	kids []*specNode
}

// treeOf builds a tree from paths: "a/b/c.txt" is a file of the given size,
// "a/empty/" an empty directory.
func treeOf(t *testing.T, paths map[string]int64) *Tree {
	t.Helper()
	root := &specNode{dir: true}
	for p, size := range paths {
		n := root
		parts := strings.Split(p, "/")
		for i, part := range parts {
			if part == "" {
				break
			}
			var next *specNode
			for _, k := range n.kids {
				if k.name == part {
					next = k
				}
			}
			if next == nil {
				next = &specNode{name: part, dir: i < len(parts)-1}
				n.kids = append(n.kids, next)
			}
			if !next.dir {
				next.size = size
			}
			n = next
		}
	}
	var recs []Record
	var emit func(n *specNode)
	emit = func(n *specNode) {
		slices.SortFunc(n.kids, func(a, b *specNode) int { return NameOrder(a.name, b.name) })
		r := Record{Name: n.name, MTime: 1000}
		if n.dir {
			r.Flags = RecDir | RecListed
			r.Children = len(n.kids)
		} else {
			r.Size, r.Alloc = n.size, (n.size+4095)/4096*4096
		}
		recs = append(recs, r)
		for _, k := range n.kids {
			emit(k)
		}
	}
	emit(root)
	tr, err := Build("/root", recordReader(recs))
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// recordReader returns the records one by one, then an error.
func recordReader(recs []Record) func(*Record) error {
	i := 0
	return func(r *Record) error {
		if i >= len(recs) {
			return ErrCorrupt
		}
		*r = recs[i]
		i++
		return nil
	}
}

func exportAll(t *testing.T, tr *Tree) []Record {
	t.Helper()
	var recs []Record
	if err := tr.Export(context.Background(), func(r *Record) error {
		recs = append(recs, *r)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return recs
}

func TestBuildTotals(t *testing.T) {
	tr := treeOf(t, map[string]int64{"a/x.bin": 100, "a/b/y.bin": 50, "z.txt": 7, "empty/": 0})
	if s, f, d := tr.Root.Size(), tr.Root.files.Load(), tr.Root.dirs.Load(); s != 157 || f != 3 || d != 3 {
		t.Fatalf("root size %d files %d dirs %d, want 157, 3, 3", s, f, d)
	}
	// Export writes back what was built.
	recs := exportAll(t, tr)
	again, err := Build("/root", recordReader(recs))
	if err != nil {
		t.Fatal(err)
	}
	if again.Root.Size() != 157 || len(again.nodes) != len(tr.nodes) {
		t.Fatalf("rebuilt: size %d, %d nodes, want 157, %d", again.Root.Size(), len(again.nodes), len(tr.nodes))
	}
}

func TestBuildRejectsBadRecords(t *testing.T) {
	cases := map[string][]Record{
		"file root":          {{Name: "r"}},
		"file with children": {{Flags: RecDir, Children: 1}, {Name: "f", Children: 2}},
		"truncated":          {{Flags: RecDir, Children: 2}, {Name: "f"}},
		"negative size":      {{Flags: RecDir, Children: 1}, {Name: "f", Size: -1}},
		"empty name":         {{Flags: RecDir, Children: 1}, {Name: ""}},
		"too many":           {{Flags: RecDir, Children: maxNodes}},
	}
	for name, recs := range cases {
		if _, err := Build("/r", recordReader(recs)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// change finds the change of the row at path ("a/b") in fully expanded rows.
func rowsByPath(d *Diff, byChange bool) map[string]Item {
	expanded := map[uint32]bool{}
	for {
		rows := d.Rows(expanded, ModeSize, 1000, byChange)
		grew := false
		for i := range rows {
			r := &rows[i]
			if r.HasChildren && !expanded[r.ID] {
				expanded[r.ID] = true
				grew = true
			}
		}
		if grew {
			continue
		}
		out := map[string]Item{}
		var stack []string
		for i := range rows {
			r := &rows[i]
			stack = append(stack[:r.Depth], r.Name)
			out[strings.Join(stack[1:], "/")] = *r
		}
		return out
	}
}

func TestDiff(t *testing.T) {
	old := treeOf(t, map[string]int64{
		"grow/a.bin":      100,
		"shrink/b.bin":    500,
		"same/c.bin":      10,
		"gone/d.bin":      30,
		"gone/sub/e.bin":  20,
		"Case/f.bin":      40,
		"oldfile.txt":     5,
		"kind/x":          1,
		"cache/1.tmp":     1,
		"cache/2.tmp":     1,
		"cache/keep.dat":  100,
		"spread/big.bin":  100,
		"spread/one.bin":  1,
		"spread/more/a.b": 1,
	})
	cur := treeOf(t, map[string]int64{
		"grow/a.bin":      300,
		"shrink/b.bin":    100,
		"same/c.bin":      10,
		"case/f.bin":      40,
		"new/g.bin":       70,
		"kind":            9,
		"cache/1.tmp":     1,
		"cache/2.tmp":     1,
		"cache/3.tmp":     30,
		"cache/4.tmp":     30,
		"cache/5.tmp":     30,
		"cache/keep.dat":  100,
		"spread/big.bin":  100,
		"spread/one.bin":  1,
		"spread/more/a.b": 1,
	})
	d, err := NewDiff(cur, true, recordReader(exportAll(t, old)))
	if err != nil {
		t.Fatal(err)
	}
	rows := rowsByPath(d, false)
	check := func(path string, size int64, isNew, removed bool) {
		t.Helper()
		r, ok := rows[path]
		switch {
		case !ok:
			t.Errorf("%s: no row", path)
		case r.Change == nil:
			t.Errorf("%s: no change", path)
		case r.Change.Size != size || r.Change.New != isNew || r.Change.Removed != removed:
			t.Errorf("%s: change %+v, want size %d new %v removed %v", path, *r.Change, size, isNew, removed)
		}
	}
	check("grow", 200, false, false)
	check("grow/a.bin", 200, false, false)
	check("shrink", -400, false, false)
	check("same/c.bin", 0, false, false)
	check("gone", -50, false, true)
	check("gone/sub", -20, false, true)
	check("gone/sub/e.bin", -20, false, true)
	check("case", 0, false, false) // only the case of the name changed
	check("new", 70, true, false)
	check("new/g.bin", 70, true, false)
	check("oldfile.txt", -5, false, true)
	check("kind", 8, false, false)
	if r := rows["gone"]; r.Size != 0 || r.Files != 0 || r.Change.Files != -2 {
		t.Errorf("gone: size %d files %d change files %d, want 0, 0, -2", r.Size, r.Files, r.Change.Files)
	}
	root := rows[""]
	wantRoot := cur.Root.Size() - old.Root.Size()
	if root.Change.Size != wantRoot {
		t.Errorf("root change %d, want %d", root.Change.Size, wantRoot)
	}

	// Sorted by growth: the largest growth first, what shrank or went last.
	byChange := d.Rows(map[uint32]bool{cur.Root.ID: true}, ModeSize, 1000, true)
	order := make([]string, 0, len(byChange))
	for _, r := range byChange[1:] {
		order = append(order, r.Name)
	}
	if order[0] != "grow" || order[len(order)-1] != "shrink" {
		t.Errorf("by change: %v, want grow first and shrink last", order)
	}

	// Case-sensitive: "Case" went and "case" is new.
	d2, err := NewDiff(cur, false, recordReader(exportAll(t, old)))
	if err != nil {
		t.Fatal(err)
	}
	rows = rowsByPath(d2, false)
	check("case", 40, true, false)
	check("Case", -40, false, true)

	// What grew most: the file that grew, the new folder as a whole, and the
	// cache, whose growth is spread over several new files, but not "grow",
	// whose growth is all a.bin's.
	grew := d.GrewMost(cur.Root.ID, 10, ModeSize)
	names := make([]string, 0, len(grew))
	for _, g := range grew {
		names = append(names, g.Name)
	}
	if !slices.Contains(names, "a.bin") || !slices.Contains(names, "cache") || !slices.Contains(names, "new") ||
		slices.Contains(names, "grow") || slices.Contains(names, "g.bin") || slices.Contains(names, "spread") {
		t.Errorf("grew most = %v", names)
	}
	if names[0] != "a.bin" {
		t.Errorf("grew most starts with %q, want a.bin", names[0])
	}

	// Gone nodes are no nodes of the tree: no file action can find them.
	for _, r := range rows {
		if r.Change.Removed {
			if !IsRemovedID(r.ID) || cur.Get(r.ID) != nil || cur.Path(r.ID) != "" {
				t.Errorf("removed row %s has a live ID %d", r.Name, r.ID)
			}
		}
	}
	if _, ok := d.Node(rows["gone/sub"].ID); !ok {
		t.Error("Node of a removed row failed")
	}
}

func TestDiffRejectsTruncatedBaseline(t *testing.T) {
	old := treeOf(t, map[string]int64{"a/b": 1, "c": 2})
	recs := exportAll(t, old)
	for n := range recs {
		if _, err := NewDiff(old, true, recordReader(recs[:n])); err == nil {
			t.Errorf("%d of %d records: no error", n, len(recs))
		}
	}
}
