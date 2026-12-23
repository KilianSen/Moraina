package scan

import (
	"slices"
	"testing"
	"time"

	"diskvis/internal/patterns"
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

// TestContentsOlderThan checks that emptying the temp folder (a rule with
// olderThanDays) leaves what was touched in the last week.
func TestContentsOlderThan(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	old, recent := now.Add(-30*24*time.Hour).Unix(), now.Add(-time.Hour).Unix()
	tr := newTree(t.TempDir())
	tag := patterns.Tag(0)
	for _, r := range tr.Rules() {
		if r.ID == "os-temp" {
			tag = r.Tag
		}
	}
	if tag == 0 {
		t.Skip("no os-temp rule on this OS")
	}
	mk := func(parent *Node, name string, flags uint32, mtime int64) *Node {
		n := &Node{Name: name, Parent: parent, MTime: mtime}
		n.setFlag(flags)
		return n
	}
	temp := mk(tr.Root, "Temp", flagDir, recent)
	temp.setTag(tag)
	tr.attach(tr.Root, []*Node{temp})
	oldFile := mk(temp, "old.tmp", 0, old)
	newFile := mk(temp, "new.tmp", 0, recent)
	oldDir := mk(temp, "setup-old", flagDir, old)
	busyDir := mk(temp, "setup-running", flagDir, old) // an old folder with a new file inside
	tr.attach(temp, []*Node{oldFile, newFile, oldDir, busyDir})
	tr.attach(oldDir, []*Node{mk(oldDir, "a", 0, old)})
	tr.attach(busyDir, []*Node{mk(busyDir, "b", 0, recent)})

	got, ok := tr.ContentsAt([]uint32{temp.ID}, now)
	if want := []uint32{oldFile.ID, oldDir.ID}; !ok || !slices.Equal(got, want) {
		t.Fatalf("Contents(Temp) = %v, %v; want %v", got, ok, want)
	}
	// An untagged folder is emptied whole.
	other := mk(tr.Root, "Other", flagDir, recent)
	tr.attach(tr.Root, []*Node{other})
	tr.attach(other, []*Node{mk(other, "x", 0, recent), mk(other, "y", 0, old)})
	if got, _ := tr.ContentsAt([]uint32{other.ID}, now); len(got) != 2 {
		t.Fatalf("Contents(untagged) = %v", got)
	}
}
