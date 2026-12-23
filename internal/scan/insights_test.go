package scan

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"diskvis/internal/patterns"
)

// ifake is a node of an in-memory tree for the insight tests, with the
// fields the heuristics read.
type ifake struct {
	name        string
	size, alloc int64 // alloc < 0 means equal to size
	mtime       int64
	dir         bool
	rule        string // a rule ID to tag the node with
	hidden      bool
	kids        []ifake
}

func ifile(name string, size int64) ifake { return ifake{name: name, size: size, alloc: -1} }
func idir(name string, kids ...ifake) ifake {
	return ifake{name: name, dir: true, kids: kids}
}

func (f ifake) at(mtime time.Time) ifake { f.mtime = mtime.Unix(); return f }
func (f ifake) tagged(rule string) ifake { f.rule = rule; return f }
func (f ifake) onDisk(alloc int64) ifake { f.alloc = alloc; return f }

var insightNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// buildInsightTree builds a tree in memory the way the scanner would, with
// sizes summed up to the root.
func buildInsightTree(t *testing.T, kids ...ifake) *Tree {
	t.Helper()
	tree := newTree(filepath.Join("C:", "root"))
	tags := map[string]patterns.Tag{}
	for _, r := range tree.Rules() {
		tags[r.ID] = r.Tag
	}
	var add func(parent *Node, kids []ifake)
	add = func(parent *Node, kids []ifake) {
		nodes := make([]*Node, len(kids))
		for i, k := range kids {
			n := &Node{Name: k.name, Parent: parent, MTime: k.mtime}
			if n.MTime == 0 {
				n.MTime = insightNow.Add(-24 * time.Hour).Unix()
			}
			if k.dir {
				n.setFlag(flagDir)
			}
			if k.hidden {
				n.setFlag(flagHidden)
			}
			if k.rule != "" {
				tag, ok := tags[k.rule]
				if !ok {
					t.Fatalf("no rule %q", k.rule)
				}
				n.setTag(tag)
			}
			nodes[i] = n
		}
		tree.attach(parent, nodes)
		for i, k := range kids {
			n := nodes[i]
			if k.dir {
				add(n, k.kids)
				for p := parent; p != nil; p = p.Parent {
					p.dirs.Add(1 + n.dirs.Load())
				}
				continue
			}
			alloc := k.alloc
			if alloc < 0 {
				alloc = k.size
			}
			for p := n; p != nil; p = p.Parent {
				p.size.Add(k.size)
				p.alloc.Add(alloc)
			}
		}
	}
	add(tree.Root, kids)
	// File counts, as the scanner keeps them: every file below a folder.
	var count func(n *Node) int64
	count = func(n *Node) int64 {
		var files int64
		for _, c := range n.children {
			if c.IsDir() {
				files += count(c)
			} else {
				files++
			}
		}
		n.files.Store(files)
		return files
	}
	count(tree.Root)
	return tree
}

func insights(t *testing.T, tree *Tree, opts InsightOptions) map[string]InsightGroup {
	t.Helper()
	res := tree.Insights(tree.Root.ID, ModeSize, insightNow, opts)
	if res == nil {
		t.Fatal("no result")
	}
	if res.Partial {
		t.Fatal("partial result")
	}
	out := map[string]InsightGroup{}
	for _, g := range res.Groups {
		out[g.Kind] = g
	}
	return out
}

func titles(g InsightGroup) []string {
	out := make([]string, 0, len(g.Findings))
	for _, f := range g.Findings {
		out = append(out, f.Title)
	}
	return out
}

func TestInsightArchives(t *testing.T) {
	tree := buildInsightTree(t, idir("Downloads",
		ifile("bvh.zip", 10*mb),
		idir("bvh", ifile("a.bvh", 30*mb)),
		ifile("Repo-Main.tar.gz", 5*mb),
		idir("repo-main", ifile("x", 1*mb)), // much smaller: partly extracted
		ifile("photos (1).7z", 2*mb),
		idir("photos", ifile("p.jpg", 2*mb)),
		ifile("lonely.zip", 50*mb),
		ifile("tiny.zip", 1000), // below the minimum
		idir("tiny"),
		ifile("notes.zip.txt", 5*mb),
		idir("notes.zip"),
	))
	g := insights(t, tree, InsightOptions{})[InsightArchives]
	got := strings.Join(titles(g), ",")
	if got != "bvh.zip,Repo-Main.tar.gz,photos (1).7z" {
		t.Fatalf("archives = %s", got)
	}
	f := g.Findings[0]
	if f.Size != 10*mb || f.Items[0].Role != RoleRedundant || f.Items[1].Role != RoleKeep || !f.Items[1].IsDir {
		t.Fatalf("bvh finding = %+v", f)
	}
	if !strings.Contains(f.Note, "fully extracted") || !strings.Contains(g.Findings[1].Note, "much smaller") {
		t.Fatalf("notes: %q / %q", f.Note, g.Findings[1].Note)
	}
	if f.Items[0].Path != filepath.Join("C:", "root", "Downloads", "bvh.zip") {
		t.Fatalf("path = %q", f.Items[0].Path)
	}
}

func TestInsightDuplicates(t *testing.T) {
	tree := func() []ifake {
		return []ifake{idir("src", ifile("a.go", 10*mb), ifile("b.go", 15*mb)), ifile("data.bin", 20*mb)}
	}
	root := buildInsightTree(t,
		idir("work", idir("project", tree()...)),
		idir("backup", idir("project copy", tree()...)),
		// Same names but one size differs: not a duplicate.
		idir("other", idir("project", idir("src", ifile("a.go", 10*mb), ifile("b.go", 15*mb+1)), ifile("data.bin", 20*mb))),
		// Below the minimum size.
		idir("s1", idir("x", ifile("a", 1), ifile("b", 2))),
		idir("s2", idir("x", ifile("a", 1), ifile("b", 2))),
	)
	g := insights(t, root, InsightOptions{})[InsightDuplicates]
	// "project" and "project copy" are equal (their names differ, which
	// is fine: a folder's own name is not part of its signature). Their
	// src folders are equal too, but that only repeats the larger pair;
	// work and backup differ by their child's name.
	if g.Count != 1 {
		t.Fatalf("duplicate groups = %v", titles(g))
	}
	f := g.Findings[0]
	if f.Count != 2 || f.Size != 45*mb || f.Total != 90*mb {
		t.Fatalf("finding = %+v", f)
	}
	paths := []string{f.Items[0].Path, f.Items[1].Path}
	if !strings.HasSuffix(paths[0], filepath.Join("work", "project")) || !strings.HasSuffix(paths[1], filepath.Join("backup", "project copy")) {
		t.Fatalf("paths = %v", paths)
	}
}

func TestInsightSequences(t *testing.T) {
	var frames, logs, photos []ifake
	for i := 1; i <= 120; i++ {
		frames = append(frames, ifile(fmt.Sprintf("frame_%04d.png", i), 1*mb))
	}
	for i := 1; i <= 5; i++ {
		name := fmt.Sprintf("app.log.%d", i)
		if i > 2 {
			name += ".gz"
		}
		logs = append(logs, ifile(name, 4*mb))
	}
	for i := 1000; i < 1005; i++ { // too few for a sequence
		photos = append(photos, ifile(fmt.Sprintf("IMG_%d.JPG", i), 20*mb))
	}
	tree := buildInsightTree(t,
		idir("render", frames...),
		idir("logs", append(logs, ifile("app.log", 1*mb))...),
		idir("camera", photos...),
	)
	g := insights(t, tree, InsightOptions{})[InsightSequences]
	if got := strings.Join(titles(g), ","); got != "frame_*.png,app.log.*" {
		t.Fatalf("sequences = %s", got)
	}
	f := g.Findings[0]
	if f.Count != 120 || f.Size != 120*mb || len(f.Items) != maxInsightItems || !strings.Contains(f.Note, "frame_0001.png to frame_0120.png") {
		t.Fatalf("frames = %+v", f)
	}
	if l := g.Findings[1]; l.Count != 5 || !strings.Contains(l.Note, "rotated logs") {
		t.Fatalf("logs = %+v", l)
	}
}

func TestInsightVersions(t *testing.T) {
	old := insightNow.Add(-400 * 24 * time.Hour)
	tree := buildInsightTree(t,
		idir("tools",
			idir("app-1.0", ifile("app.exe", 80*mb).at(old), ifile("lib.dll", 20*mb).at(old)).at(old),
			idir("app-1.1", ifile("app.exe", 85*mb), ifile("lib.dll", 20*mb)),
			idir("unrelated", ifile("x", 100*mb)),
		),
		idir("Photos", // years, even with the same month folders: not versions
			idir("2021", idir("01", ifile("IMG_1.jpg", 60*mb))),
			idir("2022", idir("01", ifile("IMG_2.jpg", 60*mb))),
		),
		idir("runs", // numbered runs with different contents: not versions
			idir("v1", ifile("a.ckpt", 60*mb)),
			idir("v2", ifile("b.ckpt", 60*mb)),
		),
		idir("docs",
			idir("thesis", ifile("thesis.tex", 40*mb)),
			idir("thesis - Copy", ifile("thesis.tex", 39*mb)).at(old),
			idir("thesis_old", ifile("draft.tex", 2*mb)), // not of similar size
		),
	)
	g := insights(t, tree, InsightOptions{})[InsightVersions]
	if g.Count != 2 {
		t.Fatalf("version groups = %v", titles(g))
	}
	var app, thesis Insight
	for _, f := range g.Findings {
		switch {
		case strings.Contains(f.Title, "app-1.0"):
			app = f
		case strings.Contains(f.Title, "thesis"):
			thesis = f
		}
	}
	if app.Count != 2 || app.Size != 100*mb {
		t.Fatalf("app = %+v", app)
	}
	for _, it := range app.Items {
		if strings.HasSuffix(it.Path, "app-1.1") != (it.Role == RoleKeep) {
			t.Fatalf("app items = %+v", app.Items)
		}
	}
	if thesis.Count != 2 || strings.Contains(thesis.Title, "thesis_old") {
		t.Fatalf("thesis = %+v", thesis)
	}
}

func TestInsightLogs(t *testing.T) {
	recent := insightNow.Add(-time.Hour)
	old := insightNow.Add(-90 * 24 * time.Hour)
	tree := buildInsightTree(t,
		idir("srv",
			ifile("server.log", 300*mb).at(recent),
			ifile("job.out", 60*mb).at(old),
			ifile("small.log", 10*mb),
			ifile("readme.txt", 80*mb), // not in a log folder
			idir("Logs", ifile("trace.txt", 70*mb).at(old)),
		),
	)
	g := insights(t, tree, InsightOptions{})[InsightLogs]
	if got := strings.Join(titles(g), ","); got != "server.log,trace.txt,job.out" {
		t.Fatalf("logs = %s", got)
	}
	if !strings.Contains(g.Findings[0].Note, "last week") || strings.Contains(g.Findings[2].Note, "last week") {
		t.Fatalf("notes: %q / %q", g.Findings[0].Note, g.Findings[2].Note)
	}
}

func TestInsightTinyFiles(t *testing.T) {
	many := func(n int, size, alloc int64) []ifake {
		out := make([]ifake, n)
		for i := range out {
			out[i] = ifile(fmt.Sprintf("f%06d", i), size).onDisk(alloc)
		}
		return out
	}
	tree := buildInsightTree(t,
		idir("data",
			idir("cache", many(30_000, 100, 4096)...),                        // ~120 MB of waste
			idir("big", many(20_000, 8192, 8192)...),                         // no waste
			idir("some", many(5_000, 100, 4096)...),                          // too few files
			idir("deps", many(12_000, 10, 16384)...).tagged("python-caches"), // a rule match, not walked
		),
	)
	g := insights(t, tree, InsightOptions{})[InsightTinyFiles]
	// data itself holds 67,000 files, but beyond the two hotspots only
	// 25,000 with 20 MB of waste: not reported again.
	if got := strings.Join(titles(g), ","); got != "deps,cache" {
		t.Fatalf("tiny = %s", got)
	}
	if g.Findings[1].Count != 30_000 || g.Findings[1].Alloc != 30_000*(4096-100) {
		t.Fatalf("cache = %+v", g.Findings[1])
	}
}

func TestInsightStaleProjects(t *testing.T) {
	ancient := insightNow.Add(-3 * 366 * 24 * time.Hour)
	recent := insightNow.Add(-2 * 24 * time.Hour)
	tree := buildInsightTree(t,
		idir("code",
			// The dependency folder was touched recently (npm install),
			// the project itself years ago.
			idir("old-site",
				ifile("package.json", 1000).at(ancient),
				ifile("index.js", 1000).at(ancient),
				idir("node_modules", ifile("x.js", 200*mb).at(recent)).tagged("node-modules").at(recent),
			).at(ancient),
			idir("active",
				ifile("Cargo.toml", 100).at(recent),
				idir("target", ifile("app", 500*mb)).tagged("rust-target").at(ancient),
			).at(ancient),
		),
	)
	g := insights(t, tree, InsightOptions{StaleAfter: 180 * 24 * time.Hour})[InsightStale]
	if g.Safety != patterns.Rebuildable || g.Count != 2 {
		t.Fatalf("group = %+v", g)
	}
	first, second := g.Findings[0], g.Findings[1]
	if first.Title != filepath.Join("old-site", "node_modules") || first.Newest != ancient.Unix() || !strings.Contains(first.Note, "3 years ago") {
		t.Fatalf("first = %+v", first)
	}
	if second.Title != filepath.Join("active", "target") || second.Newest != recent.Unix() || strings.Contains(second.Note, "Nobody") {
		t.Fatalf("second = %+v", second)
	}
	if first.Items[0].Role != RoleRedundant || first.Items[1].Role != RoleInfo {
		t.Fatalf("roles = %+v", first.Items)
	}
}

func TestInsightVMDisk(t *testing.T) {
	tree := buildInsightTree(t,
		idir("AppData", idir("wsl", ifile("ext4.vhdx", 40*gb).tagged("wsl-disk"))),
		idir("Docker", ifile("docker_data.vhdx", 20*gb).tagged("docker-disk")),
	)
	g := insights(t, tree, InsightOptions{Windows: true})[InsightVMDisks]
	if g.Count != 2 || !g.Info {
		t.Fatalf("group = %+v", g)
	}
	cmds := make([]string, 0, len(g.Findings[0].Commands))
	for _, c := range g.Findings[0].Commands {
		cmds = append(cmds, c.Command)
	}
	all := strings.Join(cmds, "\n")
	for _, want := range []string{"wsl --shutdown", "Optimize-VHD -Path '", "compact vdisk", "attach vdisk readonly"} {
		if !strings.Contains(all, want) {
			t.Errorf("commands lack %q:\n%s", want, all)
		}
	}
	if g.Findings[0].Size != 0 {
		t.Errorf("a virtual disk claims %d bytes to free", g.Findings[0].Size)
	}
	if none := insights(t, tree, InsightOptions{})[InsightVMDisks]; none.Count != 0 {
		t.Error("compaction steps outside Windows")
	}
}

func TestInsightCompression(t *testing.T) {
	tree := buildInsightTree(t,
		idir("archive", ifile("a.bin", 1*gb).onDisk(400*mb)),
		idir("dumps", ifile("big.csv", 2*gb), ifile("photo.jpg", 2*gb)),
	)
	g := insights(t, tree, InsightOptions{Windows: true})[InsightCompression]
	if got := strings.Join(titles(g), ","); got != "dumps,archive" {
		t.Fatalf("compression = %s", got)
	}
	if g.Findings[1].Size != 1*gb-400*mb || g.Findings[0].Total != 2*gb || len(g.Findings[0].Commands) != 1 {
		t.Fatalf("findings = %+v", g.Findings)
	}
}

func TestInsightsRespectSkipAndHidden(t *testing.T) {
	hidden := idir(".stash", ifile("bvh.zip", 10*mb), idir("bvh", ifile("a", 20*mb)))
	hidden.hidden = true
	tree := buildInsightTree(t,
		idir("dl", ifile("bvh.zip", 10*mb), idir("bvh", ifile("a", 20*mb))),
		hidden,
	)
	if g := insights(t, tree, InsightOptions{})[InsightArchives]; g.Count != 2 {
		t.Fatalf("archives shown = %d, want 2", g.Count)
	}
	tree.SetShowHidden(false)
	if g := insights(t, tree, InsightOptions{})[InsightArchives]; g.Count != 1 {
		t.Fatalf("archives with hidden items hidden = %d, want 1", g.Count)
	}
	id, ok := tree.Lookup(filepath.Join("C:", "root", "dl", "bvh.zip"))
	if !ok {
		t.Fatal("lookup")
	}
	if g := insights(t, tree, InsightOptions{Skip: map[uint32]bool{id: true}})[InsightArchives]; g.Count != 0 {
		t.Fatalf("ignored archive still shown: %+v", g)
	}
}

func TestInsightsBudget(t *testing.T) {
	kids := make([]ifake, 50_000)
	for i := range kids {
		kids[i] = ifile(fmt.Sprintf("f%d", i), 1)
	}
	tree := buildInsightTree(t, idir("a", kids...))
	res := tree.Insights(tree.Root.ID, ModeSize, insightNow, InsightOptions{Budget: time.Nanosecond})
	if !res.Partial {
		t.Fatal("a walk over its budget is not marked partial")
	}
	if tree.Insights(12345678, ModeSize, insightNow, InsightOptions{}) != nil {
		t.Fatal("result for an unknown ID")
	}
}

func TestVersionBase(t *testing.T) {
	cases := map[string]struct {
		base string
		kind versionKind
	}{
		"v2":               {"", versionNumber},
		"1.2.3":            {"", versionNumber},
		"2023":             {"", versionNone},
		"15":               {"", versionNone},
		"site_2023":        {"site", versionNumber},
		"old":              {"", versionCopy},
		"Backup":           {"", versionCopy},
		"Copy of Thesis":   {"thesis", versionCopy},
		"Thesis - Copy":    {"thesis", versionCopy},
		"thesis (2)":       {"thesis", versionCopy},
		"site_old":         {"site", versionCopy},
		"python-3.11.4":    {"python", versionNumber},
		"node v18":         {"node", versionNumber},
		"report.2":         {"", versionNone},
		"src":              {"", versionNone},
		"1.":               {"", versionNone},
		"IntelliJIdea2024": {"", versionNone},
	}
	for name, want := range cases {
		base, kind := versionBase(name)
		if base != want.base || kind != want.kind {
			t.Errorf("versionBase(%q) = %q, %d; want %q, %d", name, base, kind, want.base, want.kind)
		}
	}
}

func TestSequenceKey(t *testing.T) {
	var buf [64]byte
	for name, want := range map[string]string{
		"frame_0001.png": "frame_#.png",
		"IMG_1234.JPG":   "img_#.jpg",
		"app.log.12":     "app.log.#",
		"app.log.3.gz":   "app.log.#",
		"data.tar.gz":    "",
	} {
		key, ok := sequenceKey(name, buf[:])
		if got := string(key); (want == "") == ok || (ok && got != want) {
			t.Errorf("sequenceKey(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
	if got := archiveStem("Repo.TAR.GZ"); got != "Repo" {
		t.Errorf("archiveStem = %q", got)
	}
	if got := stripCopyNumber("bvh (12)"); got != "bvh" {
		t.Errorf("stripCopyNumber = %q", got)
	}
}
