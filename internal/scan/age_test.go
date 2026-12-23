package scan

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// named returns the node at the slash-separated path below the root.
func named(t *testing.T, tr *Tree, path string) *Node {
	t.Helper()
	id, ok := tr.Lookup(filepath.Join(tr.RootPath, filepath.FromSlash(path)))
	if !ok {
		t.Fatalf("no node %s", path)
	}
	return tr.Get(id)
}

func TestAgeBuckets(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	ago := func(y, m, d int) int64 { return now.AddDate(-y, -m, -d).Unix() }
	tr := buildTree(
		file("new.txt", 1),
		file("future.txt", 2),
		file("month.txt", 4),
		dir("mid", file("three.txt", 8), file("nine.txt", 16)),
		dir("old",
			file("eighteen.txt", 32),
			dir("deep", file("three-years.txt", 64), file("ten-years.txt", 128)),
		),
		file("unknown.txt", 256),
		dir(".hidden", file("h.txt", 512)),
	)
	set := func(p string, mtime int64) { named(t, tr, p).mtime.Store(mtime) }
	set("new.txt", ago(0, 0, 1))
	set("future.txt", now.Add(time.Hour).Unix())
	set("month.txt", ago(0, 1, 0)) // exactly a month: still the newer bucket, as age<1mo says
	set("mid", ago(0, 0, 2))
	set("mid/three.txt", ago(0, 3, 0))
	set("mid/nine.txt", ago(0, 9, 0))
	set("old", ago(3, 0, 0))
	set("old/eighteen.txt", ago(1, 6, 0))
	set("old/deep", ago(5, 0, 0))
	set("old/deep/three-years.txt", ago(3, 0, 0))
	set("old/deep/ten-years.txt", ago(10, 0, 0))
	set(".hidden", ago(0, 0, 3))
	set(".hidden/h.txt", ago(0, 0, 3))
	named(t, tr, ".hidden").setFlag(flagHidden)

	rep := tr.Age(tr.Root.ID, ModeSize, now, AgeOptions{})
	want := []struct {
		key         string
		size, files int64
	}{
		{"1mo", 1 + 2 + 4 + 512, 4},
		{"6mo", 8, 1},
		{"1y", 16, 1},
		{"2y", 32, 1},
		{"5y", 64, 1},
		{"old", 128, 1},
		{"unknown", 256, 1},
	}
	if len(rep.Buckets) != len(want) {
		t.Fatalf("buckets = %+v", rep.Buckets)
	}
	for i, w := range want {
		b := rep.Buckets[i]
		if b.Key != w.key || b.Size != w.size || b.Alloc != w.size || b.Files != w.files {
			t.Errorf("bucket %d = %+v, want %+v", i, b, w)
		}
	}
	if rep.Buckets[6].Query != "" || rep.Buckets[0].Query != "is:file age<1mo" || rep.Buckets[5].Query != "is:file age>5y" {
		t.Errorf("queries: %q %q %q", rep.Buckets[0].Query, rep.Buckets[1].Query, rep.Buckets[5].Query)
	}

	// Each bucket's query finds exactly the files it counts.
	for _, b := range rep.Buckets[:6] {
		res, err := tr.Search(context.Background(), SearchRequest{Query: b.Query, Scope: tr.Root.ID}, now)
		if err != nil || res.Error != nil {
			t.Fatal(err, res.Error)
		}
		if int64(res.Total) != b.Files || res.Size != b.Size {
			t.Errorf("query %q: %d files, %d bytes; bucket %+v", b.Query, res.Total, res.Size, b)
		}
	}

	// "old" is stale (its newest file is 18 months old) and holds the
	// stale "deep": only the outer one is listed. "mid" has a new folder
	// time and is not.
	if len(rep.Oldest) != 1 || rep.Oldest[0].Path != filepath.Join(tr.RootPath, "old") ||
		rep.Oldest[0].Size != 32+64+128 || rep.Oldest[0].Newest != ago(1, 6, 0) {
		t.Fatalf("oldest = %+v", rep.Oldest)
	}
	// A longer threshold lists only "deep" (newest: 3 years).
	rep = tr.Age(tr.Root.ID, ModeSize, now, AgeOptions{StaleAfter: 2 * 365 * 24 * time.Hour})
	if len(rep.Oldest) != 1 || rep.Oldest[0].Path != filepath.Join(tr.RootPath, "old", "deep") {
		t.Fatalf("oldest (2y) = %+v", rep.Oldest)
	}

	// Hidden items are left out while the tree hides them.
	tr.SetShowHidden(false)
	rep = tr.Age(tr.Root.ID, ModeSize, now, AgeOptions{})
	if b := rep.Buckets[0]; b.Files != 3 || b.Size != 7 {
		t.Fatalf("hidden: bucket %+v", b)
	}

	// Scoped to a folder, and unknown IDs give empty buckets.
	rep = tr.Age(named(t, tr, "mid").ID, ModeSize, now, AgeOptions{})
	if rep.Buckets[1].Files != 1 || rep.Buckets[2].Files != 1 || rep.Buckets[0].Files != 0 {
		t.Fatalf("scoped = %+v", rep.Buckets)
	}
	rep = tr.Age(9999, ModeSize, now, AgeOptions{})
	if len(rep.Buckets) != 7 || rep.Buckets[0].Files != 0 || rep.Oldest == nil {
		t.Fatalf("unknown id = %+v", rep)
	}
}

func TestTreemapAges(t *testing.T) {
	tr := buildTree(
		file("a.txt", 10),
		dir("d", file("b.txt", 10), dir("e", file("c.txt", 10))),
	)
	named(t, tr, "a.txt").mtime.Store(100)
	named(t, tr, "d").mtime.Store(50)
	named(t, tr, "d/b.txt").mtime.Store(200)
	named(t, tr, "d/e").mtime.Store(10)
	named(t, tr, "d/e/c.txt").mtime.Store(300)

	// With a budget of 3 nodes, "d" is not expanded: it gets the newest time inside.
	out := tr.treemap(tr.Root.ID, ModeSize, 3)
	if len(out.C) != 2 || len(out.C[0].C) != 0 {
		t.Fatalf("layout = %+v", out)
	}
	full := tr.TreemapAges(tr.Root.ID, ModeSize)
	times := map[string]int64{}
	var walk func(n *TMNode)
	walk = func(n *TMNode) {
		times[n.Name] = n.T
		for _, c := range n.C {
			walk(c)
		}
	}
	walk(full)
	if times["a.txt"] != 100 || times["b.txt"] != 200 || times["c.txt"] != 300 || times["d"] != 0 {
		t.Fatalf("times = %v", times)
	}
	if tr.TreemapAges(9999, ModeSize) != nil {
		t.Fatal("unknown id")
	}
}
