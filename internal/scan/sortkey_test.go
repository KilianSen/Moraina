package scan

import (
	"slices"
	"testing"
)

// topNames returns the names of the rows at depth 1.
func topNames(rows []Item) []string {
	var out []string
	for i := range rows {
		if rows[i].Depth == 1 {
			out = append(out, rows[i].Name)
		}
	}
	return out
}

func TestRowsBySortKey(t *testing.T) {
	tr := buildTree(
		dir("big", file("a", 900), file("b", 900)),                              // avg 900, 0 folders
		dir("many", dir("x", dir("y")), dir("z"), file("c", 10), file("d", 10)), // 3 folders, avg 10
		dir("mid", dir("q"), file("e", 300)),                                    // 1 folder, avg 300
		file("loose", 5000),
	)
	// Compress "mid": half of it is saved on disk.
	mid := tr.Root.children[2]
	mid.alloc.Add(-150)
	tr.Root.alloc.Add(-150)
	all := map[uint32]bool{tr.Root.ID: true}

	cases := []struct {
		key  SortKey
		want []string
	}{
		{SortSize, []string{"loose", "big", "mid", "many"}},
		{SortDirs, []string{"many", "mid", "big", "loose"}},
		{SortAvgSize, []string{"big", "mid", "many", "loose"}},
		{SortSaved, []string{"mid", "loose", "big", "many"}},
	}
	for _, c := range cases {
		if got := topNames(tr.RowsBy(all, ModeSize, 50, c.key)); !slices.Equal(got, c.want) {
			t.Errorf("key %d: got %v, want %v", c.key, got, c.want)
		}
	}

	// The limit keeps the first by key; the rest make up the "more" row.
	rows := tr.RowsBy(all, ModeSize, 2, SortDirs)
	if got := topNames(rows); !slices.Equal(got, []string{"many", "mid", "2 more items"}) {
		t.Fatalf("limited: got %v", got)
	}
	more := rows[len(rows)-1]
	if more.More != 2 || more.Size != 1800+5000 {
		t.Errorf("more row: %d items, size %d; want 2 items, size 6800", more.More, more.Size)
	}
	// Parent sizes still add up the sizes, whatever the order.
	for i := range rows[1:] {
		r := &rows[i+1]
		if r.ParentSize != tr.Root.Size() {
			t.Errorf("%s: parent size %d, want %d", r.Name, r.ParentSize, tr.Root.Size())
		}
	}
}

func TestParseSortKey(t *testing.T) {
	for in, want := range map[string]SortKey{"": SortSize, "size": SortSize, "dirs": SortDirs, "avgSize": SortAvgSize, "saved": SortSaved, "bogus": SortSize} {
		if got := ParseSortKey(in); got != want {
			t.Errorf("ParseSortKey(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestSaved(t *testing.T) {
	cases := []struct {
		name                       string
		size, alloc                int64
		isDir, link, cloud, linked bool
		want                       int64
	}{
		{"compressed file", 1000, 400, false, false, false, false, 600},
		{"slack", 1000, 4096, false, false, false, false, 0},
		{"cloud file", 1000, 0, false, false, true, false, 0},
		{"hard link", 1000, 0, false, false, false, true, 0},
		{"link", 1000, 0, false, true, false, false, 0},
		{"folder with cloud files", 1000, 0, true, false, true, false, 1000},
	}
	for _, c := range cases {
		if got := Saved(c.size, c.alloc, c.isDir, c.link, c.cloud, c.linked); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}
