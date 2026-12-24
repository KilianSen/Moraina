package scan

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fake describes a node of a tree built in memory: a file with a size, or
// a directory with children.
type fake struct {
	name string
	size int64
	kids []fake
	dir  bool
}

func file(name string, size int64) fake  { return fake{name: name, size: size} }
func dir(name string, kids ...fake) fake { return fake{name: name, kids: kids, dir: true} }
func manyFiles(n int, size int64) []fake {
	out := make([]fake, n)
	for i := range out {
		out[i] = file(fmt.Sprintf("File%07d.bin", i), size)
	}
	return out
}

// buildTree attaches kids below a new root the way the scanner does.
func buildTree(kids ...fake) *Tree {
	t := newTree(filepath.Join("C:", "root"))
	var add func(parent *Node, kids []fake)
	add = func(parent *Node, kids []fake) {
		nodes := make([]*Node, len(kids))
		for i, k := range kids {
			n := &Node{Name: k.name, Parent: parent}
			if k.dir {
				n.setFlag(flagDir)
			}
			nodes[i] = n
		}
		t.attach(parent, nodes)
		for i, k := range kids {
			n := nodes[i]
			if k.dir {
				add(n, k.kids)
				for p := parent; p != nil; p = p.Parent {
					p.dirs.Add(1)
				}
				continue
			}
			for p := n; p != nil; p = p.Parent {
				p.size.Add(k.size)
				p.alloc.Add(k.size)
				if p != n {
					p.files.Add(1)
				}
			}
		}
	}
	add(t.Root, kids)
	return t
}

func TestCompareFold(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"abc", "ABC", 0},
		{"abc", "abd", -1},
		{"Zeta", "alpha", 1},
		{"ab", "abc", -1},
		{"Äpfel", "äpfel", 0},
		{"äb", "äc", -1},
		{"", "", 0},
	} {
		if got := compareFold(c.a, c.b); got != c.want {
			t.Errorf("compareFold(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := compareFold(c.b, c.a); got != -c.want {
			t.Errorf("compareFold(%q, %q) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}

func TestRowsOrderAndMore(t *testing.T) {
	tr := buildTree(
		file("b.bin", 10), file("A.bin", 10), file("a.bin", 10), // ties: by name, ignoring case first
		dir("d1", file("x", 5), dir("e", file("y", 3))),
		file("small", 1),
	)
	rows := tr.Rows(map[uint32]bool{0: true}, ModeSize, 3)
	names := make([]string, 0, len(rows)-1)
	for _, r := range rows[1:] {
		names = append(names, r.Name)
	}
	if got := strings.Join(names, ","); got != "A.bin,a.bin,b.bin,2 more items" {
		t.Fatalf("rows = %s", got)
	}
	more := rows[len(rows)-1]
	// d1 holds two files and one directory of its own, small is one file.
	if more.More != 2 || more.Size != 9 || more.Files != 3 || more.Dirs != 2 {
		t.Fatalf("more row = %+v, want 2 items, 9 bytes, 3 files, 2 dirs", more)
	}
	for _, r := range rows[1:] {
		if r.ParentSize != 39 {
			t.Fatalf("parent size = %d, want 39", r.ParentSize)
		}
	}
	// The same query gives the same order every time.
	for range 5 {
		again := tr.Rows(map[uint32]bool{0: true}, ModeSize, 3)
		for i := range rows {
			if again[i].ID != rows[i].ID {
				t.Fatal("order changed between queries")
			}
		}
	}
}

func TestRowsParentSizeNotBelowChildren(t *testing.T) {
	tr := buildTree(file("a", 10), file("b", 20))
	// As if the scanner had added to a child but not yet to the root.
	tr.Root.children[0].size.Add(100)
	rows := tr.Rows(map[uint32]bool{0: true}, ModeSize, 10)
	for _, r := range rows[1:] {
		if r.Size > r.ParentSize {
			t.Fatalf("row %s: size %d > parent size %d", r.Name, r.Size, r.ParentSize)
		}
	}
}

func TestExtensions(t *testing.T) {
	tr := buildTree(
		file(".Xresources", 1), file(".DS_Store", 2), file(".bashrc", 4),
		file("foo.", 8), file("a.TXT", 16), file("b.txt", 32), file("noext", 64),
		file("x.verylongextension123", 128),
	)
	got := map[string]ExtStat{}
	for _, e := range tr.Extensions(0, ModeSize) {
		got[e.Ext] = e
	}
	if len(got) != 2 || got[".txt"].Count != 2 || got[".txt"].Size != 48 || got[""].Count != 6 {
		t.Fatalf("extensions = %+v", got)
	}
}

func TestExtensionsTieOrder(t *testing.T) {
	tr := buildTree(file("a.c", 1), file("a.b", 1), file("a.a", 1))
	exts := tr.Extensions(0, ModeSize)
	if exts[0].Ext != ".a" || exts[1].Ext != ".b" || exts[2].Ext != ".c" {
		t.Fatalf("extensions = %+v", exts)
	}
}

func TestTopFilesLimit(t *testing.T) {
	tr := buildTree(file("a", 1), file("b", 2))
	if got := tr.TopFiles(0, 0, ModeSize); got != nil {
		t.Fatalf("limit 0: %+v", got)
	}
	if got := tr.TopFiles(0, -1, ModeSize); got != nil {
		t.Fatalf("limit -1: %+v", got)
	}
	tr = buildTree(file("z", 5), file("y", 5), file("x", 5), file("big", 9))
	got := tr.TopFiles(0, 3, ModeSize)
	if len(got) != 3 || got[0].Name != "big" || got[1].Name != "x" || got[2].Name != "y" {
		t.Fatalf("top files = %+v", got)
	}
}

func TestTreemapBudget(t *testing.T) {
	tr := buildTree(append(manyFiles(20, 1000), file("tiny", 1))...)
	tm := tr.treemap(0, ModeSize, 10)
	nodes := 1 + len(tm.C)
	if nodes > 10 {
		t.Fatalf("%d nodes, budget 10", nodes)
	}
	last := tm.C[len(tm.C)-1]
	if last.Other != 13 || !strings.Contains(last.Name, "other items") {
		t.Fatalf("rest node = %+v, want 13 other items", last)
	}
	var sum int64
	for _, c := range tm.C {
		sum += c.V
	}
	if sum != tm.V {
		t.Fatalf("children sum %d, total %d", sum, tm.V)
	}
}

func TestRemovedNodesNotServed(t *testing.T) {
	tr := buildTree(dir("gone", file("x", 1)), file("keep", 1))
	gone := tr.Root.children[0]
	if err := tr.remove(gone.ID, nil); err != nil {
		t.Fatal(err)
	}
	if kids := tr.SortedChildren(gone.ID, ModeSize); kids != nil {
		t.Fatalf("children of removed node: %+v", kids)
	}
	if g := tr.Cleanup(gone.ID, ModeSize, time.Now()); g != nil {
		t.Fatalf("cleanup of removed node: %+v", g)
	}
	if kids := tr.SortedChildren(0, ModeSize); len(kids) != 1 || kids[0].Name != "keep" {
		t.Fatalf("root children = %+v", kids)
	}
}

func TestCleanupInsideMatch(t *testing.T) {
	tr := buildTree(dir("web", dir("node_modules", dir("a", file("index.js", 100)))))
	nm := tr.Root.children[0].children[0]
	nm.setTag(1)
	inner := nm.children[0]
	groups := tr.Cleanup(inner.ID, ModeSize, time.Now())
	if len(groups) != 1 || groups[0].Count != 1 || groups[0].Items[0].ID != nm.ID {
		t.Fatalf("groups = %+v, want the enclosing match", groups)
	}
}

// BenchmarkRowsHugeDir measures a tree-view poll of a folder with half a
// million entries, which used to take seconds under the read lock.
func BenchmarkRowsHugeDir(b *testing.B) {
	tr := buildTree(dir("big", manyFiles(500_000, 1)...))
	big := tr.Root.children[0].ID
	expanded := map[uint32]bool{0: true, big: true}
	b.ReportAllocs()
	for b.Loop() {
		tr.Rows(expanded, ModeSize, 2000)
	}
}

func BenchmarkTreemapHugeDir(b *testing.B) {
	tr := buildTree(dir("big", manyFiles(500_000, 1)...))
	b.ReportAllocs()
	for b.Loop() {
		tr.Treemap(0, ModeSize)
	}
}

func BenchmarkSortedChildrenHugeDir(b *testing.B) {
	tr := buildTree(dir("big", manyFiles(500_000, 1)...))
	big := tr.Root.children[0].ID
	b.ReportAllocs()
	for b.Loop() {
		tr.SortedChildren(big, ModeSize)
	}
}
