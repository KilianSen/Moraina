package scan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"diskvis/internal/patterns"
)

// findNode returns the node at the slash-separated path below the root.
func findNode(t testing.TB, tr *Tree, path string) *Node {
	t.Helper()
	n := tr.Root
outer:
	for _, name := range splitSlash(path) {
		for _, c := range n.children {
			if c.Name == name {
				n = c
				continue outer
			}
		}
		t.Fatalf("no node %s", path)
	}
	return n
}

func splitSlash(p string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(p); i++ {
		if i == len(p) || p[i] == '/' {
			if i > start {
				out = append(out, p[start:i])
			}
			start = i + 1
		}
	}
	return out
}

func searchTree(t *testing.T) *Tree {
	t.Helper()
	tr := buildTree(
		dir("Downloads",
			file("Win11.iso", 6<<30),
			file("ubuntu.ISO", 4<<30),
			file("setup.exe", 100<<20),
			file("IMG_0001.jpg", 3<<20),
			file("IMG_01.jpg", 2<<20),
		),
		dir("proj",
			dir("node_modules",
				dir("left-pad", file("index.js", 1000)),
				file("big.bin", 50<<20),
			),
			dir("src", file("main.go", 2000), file("report.md", 500)),
			file("Report Final.docx", 300<<10),
		),
		dir("Videos", file("holiday.mkv", 2<<30), file("clip.MP4", 200<<20)),
		dir("empty"),
	)
	findNode(t, tr, "proj/node_modules").setTag(1)
	dates := map[string]string{
		"Downloads/Win11.iso":  "2023-05-01",
		"Downloads/ubuntu.ISO": "2025-02-01",
		"Videos/holiday.mkv":   "2026-06-01",
		"proj/src/main.go":     "2026-06-10",
	}
	for p, d := range dates {
		ts, err := time.Parse(time.DateOnly, d)
		if err != nil {
			t.Fatal(err)
		}
		findNode(t, tr, p).MTime = ts.Unix()
	}
	return tr
}

func names(items []SearchItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Name
	}
	return out
}

func search(t *testing.T, tr *Tree, req SearchRequest) SearchResult {
	t.Helper()
	res, err := tr.Search(context.Background(), req, testNow)
	if err != nil {
		t.Fatalf("Search(%+v): %v", req, err)
	}
	if res.Error != nil {
		t.Fatalf("Search(%q): %s", req.Query, res.Error.Msg)
	}
	return res
}

func TestSearch(t *testing.T) {
	tr := searchTree(t)
	rules := patterns.Default().Rules()
	first := rules[0].ID
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"*.iso", []string{"Win11.iso", "ubuntu.ISO"}},
		{"report", []string{"Report Final.docx", "report.md"}},
		{"report is:file -ext:md", []string{"Report Final.docx"}},
		{"IMG_????.jpg", []string{"IMG_0001.jpg"}},
		{`re:^img_\d+\.jpg$`, []string{"IMG_0001.jpg", "IMG_01.jpg"}},
		{"type:video", []string{"holiday.mkv", "clip.MP4"}},
		{"type:disk-image size>5GB", []string{"Win11.iso"}},
		{"size>=2GB is:file", []string{"Win11.iso", "ubuntu.ISO", "holiday.mkv"}},
		{"size:1MB..3MB", []string{"IMG_0001.jpg", "IMG_01.jpg"}},
		{"modified<2025-01-01 is:file", []string{"Win11.iso"}},
		{"modified:2026-06", []string{"holiday.mkv", "main.go"}},
		{"age<30d", []string{"holiday.mkv", "main.go"}},
		{"rule:" + first, []string{"node_modules"}},
		{"is:tagged", []string{"node_modules"}},
		{"in:node_modules", []string{"big.bin", "index.js", "left-pad"}},
		{"*.js -in:node_modules", []string{}},
		{"path:proj/src", []string{"src", "main.go", "report.md"}},
		{`path:"proj\src" is:file`, []string{"main.go", "report.md"}},
		{"-path:proj is:file size<1MB", []string{}},
		{"is:folder is:empty", []string{"empty"}},
		{"is:file is:folder", []string{}},
	} {
		res := search(t, tr, SearchRequest{Query: c.query, Scope: tr.Root.ID})
		if got := names(res.Items); !slices.Equal(got, c.want) {
			t.Errorf("Search(%q) = %q, want %q", c.query, got, c.want)
		}
		if res.Total != len(c.want) {
			t.Errorf("Search(%q).Total = %d, want %d", c.query, res.Total, len(c.want))
		}
	}
}

func TestSearchScopeAndPathBelowRoot(t *testing.T) {
	tr := searchTree(t)
	proj := findNode(t, tr, "proj")
	res := search(t, tr, SearchRequest{Query: "report", Scope: proj.ID})
	if got := names(res.Items); !slices.Equal(got, []string{"Report Final.docx", "report.md"}) {
		t.Errorf("scoped search = %q", got)
	}
	// path: still sees the path from the scanned folder, not the scope.
	res = search(t, tr, SearchRequest{Query: "path:proj/src/main", Scope: proj.ID})
	if got := names(res.Items); !slices.Equal(got, []string{"main.go"}) {
		t.Errorf("path below scope = %q", got)
	}
	// The scope itself is not a result.
	res = search(t, tr, SearchRequest{Query: "proj", Scope: proj.ID})
	if res.Total != 0 {
		t.Errorf("scope listed itself: %q", names(res.Items))
	}
	// in: counts the folders above the scope too.
	nm := findNode(t, tr, "proj/node_modules")
	res = search(t, tr, SearchRequest{Query: "in:proj is:file", Scope: nm.ID})
	if res.Total != 2 {
		t.Errorf("in: above scope = %q", names(res.Items))
	}
}

func TestSearchTotalsCountNestedOnce(t *testing.T) {
	tr := searchTree(t)
	// Matches proj, node_modules … and files inside them.
	res := search(t, tr, SearchRequest{Query: "path:proj", Scope: tr.Root.ID})
	proj := findNode(t, tr, "proj")
	if res.Size != proj.Size() {
		t.Errorf("Size = %d, want %d (proj alone)", res.Size, proj.Size())
	}
	if res.Total != 9 {
		t.Errorf("Total = %d, want 9", res.Total)
	}
}

func TestSearchSortAndLimit(t *testing.T) {
	tr := searchTree(t)
	for _, c := range []struct {
		sort    string
		reverse bool
		want    []string
	}{
		{"size", false, []string{"Win11.iso", "ubuntu.ISO", "holiday.mkv"}},
		{"size", true, []string{"report.md", "index.js", "main.go"}},
		{"name", false, []string{"big.bin", "clip.MP4", "holiday.mkv"}},
		{"date", false, []string{"main.go", "holiday.mkv", "ubuntu.ISO"}},
		{"path", false, []string{"IMG_0001.jpg", "IMG_01.jpg", "setup.exe"}},
		{"path", true, []string{"holiday.mkv", "clip.MP4", "report.md"}},
	} {
		res := search(t, tr, SearchRequest{Query: "is:file", Scope: tr.Root.ID, Sort: c.sort, Reverse: c.reverse, Limit: 3})
		if got := names(res.Items); !slices.Equal(got, c.want) {
			t.Errorf("sort %s reverse %v = %q, want %q", c.sort, c.reverse, got, c.want)
		}
		if res.Total != 12 {
			t.Errorf("Total = %d, want 12", res.Total)
		}
	}
}

func TestSearchErrors(t *testing.T) {
	tr := searchTree(t)
	res, err := tr.Search(context.Background(), SearchRequest{Query: "size>huge", Scope: tr.Root.ID}, testNow)
	if err != nil || res.Error == nil || res.Error.End != 9 {
		t.Errorf("bad query: %+v, %v", res, err)
	}
	if _, err := tr.Search(context.Background(), SearchRequest{Query: "x", Scope: 9999}, testNow); !errors.Is(err, ErrUnknownNode) {
		t.Errorf("unknown scope: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	big := buildTree(manyFiles(yieldEvery*2, 1)...)
	if _, err := big.Search(ctx, SearchRequest{Query: "file", Scope: big.Root.ID}, testNow); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled search: %v", err)
	}
}

func TestSummarize(t *testing.T) {
	tr := searchTree(t)
	proj := findNode(t, tr, "proj")
	nm := findNode(t, tr, "proj/node_modules")
	iso := findNode(t, tr, "Downloads/Win11.iso")
	s := tr.Summarize([]uint32{nm.ID, proj.ID, iso.ID, nm.ID, 9999})
	if s.Count != 3 || s.Top != 2 || s.Size != proj.Size()+iso.Size() {
		t.Errorf("Summarize = %+v", s)
	}
	if !slices.Equal(s.TopIDs, []uint32{proj.ID, iso.ID}) {
		t.Errorf("TopIDs = %v", s.TopIDs)
	}
	if s.Files != proj.files.Load()+1 {
		t.Errorf("Files = %d", s.Files)
	}
}

// syntheticTree builds a tree of about n nodes shaped like a real disk:
// folders of 20 entries, 4 of them subfolders, with assorted extensions.
func syntheticTree(n int) *Tree {
	t := newTree(filepath.Join("C:", "bench"))
	exts := []string{".txt", ".jpg", ".go", ".iso", ".mp4", ".dll", ".json", ".png"}
	count := 0
	queue := []*Node{t.Root}
	for len(queue) > 0 && count < n {
		d := queue[0]
		queue = queue[1:]
		kids := make([]*Node, 20)
		for i := range kids {
			k := &Node{Parent: d, MTime: int64(1.6e9 + count*97%3e7)}
			if i < 4 {
				k.Name = "Folder " + strconv.Itoa(count)
				k.setFlag(flagDir)
				queue = append(queue, k)
			} else {
				k.Name = "some_file_name_" + strconv.Itoa(count) + exts[count%len(exts)]
				size := int64(count%100000) * 37
				k.size.Store(size)
				k.alloc.Store(size)
			}
			kids[i] = k
			count++
		}
		t.attach(d, kids)
	}
	return t
}

func benchNodes() int {
	if n, err := strconv.Atoi(os.Getenv("DISKVIS_BENCH_NODES")); err == nil && n > 0 {
		return n
	}
	return 1 << 20
}

func BenchmarkSearch(b *testing.B) {
	n := benchNodes()
	tr := syntheticTree(n)
	for _, q := range []string{"file_name_12", "*.iso", "re:_12\\d+\\.go$", "size>3MB is:file", "path:folder", "type:video age>1y"} {
		b.Run(fmt.Sprintf("%dk/%s", n>>10, q), func(b *testing.B) {
			for b.Loop() {
				res, err := tr.Search(context.Background(), SearchRequest{Query: q, Scope: tr.Root.ID, Limit: 500}, testNow)
				if err != nil || res.Error != nil {
					b.Fatal(err, res.Error)
				}
			}
		})
	}
}

func TestSearchHidden(t *testing.T) {
	tr := searchTree(t)
	findNode(t, tr, "proj/node_modules").setFlag(flagHidden)
	findNode(t, tr, "Downloads/setup.exe").setFlag(flagHidden)
	q := func(query string) SearchResult {
		return search(t, tr, SearchRequest{Query: query, Scope: tr.Root.ID})
	}
	// Shown: hidden items are searched like the others.
	if got := names(q("*.exe").Items); !slices.Equal(got, []string{"setup.exe"}) {
		t.Errorf("shown: *.exe = %q", got)
	}
	// Hidden: they and everything inside them are left out, and counted.
	tr.SetShowHidden(false)
	if res := q("*.exe"); len(res.Items) != 0 || res.SkippedHidden != 2 {
		t.Errorf("hidden: *.exe = %q, skipped %d", names(res.Items), res.SkippedHidden)
	}
	if got := names(q("in:node_modules").Items); len(got) != 0 {
		t.Errorf("hidden: in:node_modules = %q", got)
	}
	// is:hidden asks for them.
	if got := names(q("is:hidden").Items); !slices.Equal(got, []string{"setup.exe", "node_modules"}) &&
		!slices.Equal(got, []string{"node_modules", "setup.exe"}) {
		t.Errorf("is:hidden = %q", got)
	}
	if got := names(q("index.js is:hidden").Items); len(got) != 0 {
		t.Errorf("index.js is:hidden = %q (not hidden itself)", got)
	}
	// -is:hidden does not.
	if res := q("-is:hidden *.exe"); len(res.Items) != 0 {
		t.Errorf("-is:hidden *.exe = %q", names(res.Items))
	}
}
