package scan

import (
	"slices"
	"testing"
)

func TestContents(t *testing.T) {
	tr := newTree(t.TempDir())
	mk := func(parent *Node, name string, flags uint32) *Node {
		n := &Node{Name: name, Parent: parent}
		n.setFlag(flags)
		return n
	}
	temp := mk(tr.Root, "Temp", flagDir)
	dump := mk(tr.Root, "crash.dmp", 0)
	tr.attach(tr.Root, []*Node{temp, dump})
	x := mk(temp, "x.tmp", 0)
	sub := mk(temp, "sub", flagDir)
	gone := mk(temp, "gone", 0)
	tr.attach(temp, []*Node{x, sub, gone})
	gone.setFlag(flagRemoved)

	got, ok := tr.Contents([]uint32{temp.ID, dump.ID, x.ID})
	if want := []uint32{x.ID, sub.ID, dump.ID}; !ok || !slices.Equal(got, want) {
		t.Fatalf("Contents = %v, %v; want %v", got, ok, want)
	}
	if got, ok := tr.Contents([]uint32{gone.ID}); ok || got != nil {
		t.Fatalf("Contents(removed) = %v, %v", got, ok)
	}
	if _, ok := tr.Contents([]uint32{9999}); ok {
		t.Fatal("Contents(unknown) ok")
	}
}
