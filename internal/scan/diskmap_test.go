package scan

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestMapFiles(t *testing.T) {
	tr := buildTree(file("a", 10), dir("d", file("b", 20), file("empty", 0), dir("e", file("c", 30))), file("cloud", 40), file("link", 50))
	var cloud, b *Node
	for _, c := range tr.Root.children {
		switch c.Name {
		case "cloud":
			cloud = c
		case "link":
			// A further hard link: data, its allocation counted elsewhere.
			c.alloc.Store(0)
		}
	}
	cloud.setFlag(flagCloud)
	got := tr.MapFiles(tr.Root.ID)
	names := make([]string, 0, len(got))
	for _, f := range got {
		names = append(names, f.Name)
		if f.Alloc <= 0 && f.Name != "link" {
			t.Errorf("%s: alloc %d", f.Name, f.Alloc)
		}
		if p := tr.Path(f.ID); filepath.Base(p) != f.Name {
			t.Errorf("path %s for %s", p, f.Name)
		}
		if f.Name == "b" {
			b = tr.Get(f.ID)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"a", "b", "c", "link"}) {
		t.Errorf("got %v, want a b c link (no empty or cloud file)", names)
	}
	if b == nil {
		t.Fatal("b not found")
	}
	if got := tr.MapFiles(b.ID); len(got) != 1 || got[0].ID != b.ID {
		t.Errorf("a file: %+v", got)
	}
	if got := tr.MapFiles(9999); got != nil {
		t.Errorf("unknown id: %+v", got)
	}

	ids := tr.FileIDs(b.Parent.ID) // d: b, empty, c
	if len(ids) != 3 {
		t.Errorf("FileIDs(d) = %v", ids)
	}
	if ids := tr.FileIDs(b.ID); !slices.Equal(ids, []uint32{b.ID}) {
		t.Errorf("FileIDs(b) = %v", ids)
	}
	if ids := tr.FileIDs(9999); ids != nil {
		t.Errorf("unknown id: %v", ids)
	}

	if p, name, ok := tr.Parent(b.ID); !ok || name != "b" || p != b.Parent.ID {
		t.Errorf("Parent(b) = %d %q %v", p, name, ok)
	}
	if _, _, ok := tr.Parent(tr.Root.ID); ok {
		t.Error("Parent(root): ok")
	}
	if _, _, ok := tr.Parent(9999); ok {
		t.Error("Parent(unknown): ok")
	}
}
