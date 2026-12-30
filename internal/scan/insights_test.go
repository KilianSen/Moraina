package scan

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"moraina/internal/patterns"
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
	linked      bool // a further hard link (flagLinked)
	kids        []ifake
}

func ifile(name string, size int64) ifake { return ifake{name: name, size: size, alloc: -1} }
func idir(name string, kids ...ifake) ifake {
	return ifake{name: name, dir: true, kids: kids}
}

func (f ifake) at(mtime time.Time) ifake { f.mtime = mtime.Unix(); return f }
func (f ifake) tagged(rule string) ifake { f.rule = rule; return f }
func (f ifake) onDisk(alloc int64) ifake { f.alloc = alloc; return f }

// link makes f a further hard link of a file counted elsewhere.
func (f ifake) link() ifake { f.alloc, f.linked = 0, true; return f }

var insightNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// buildInsightTree builds a tree in memory the way the scanner would, with
// sizes summed up to the root.
func buildInsightTree(t testing.TB, kids ...ifake) *Tree {
	t.Helper()
	return buildInsightTreeWith(t, patterns.Default(), kids...)
}

// windowsRules are the built-in rules as compiled on Windows, for findings
// about Windows-only rules (WSL disks) on any test machine.
func windowsRules() *patterns.Matcher {
	env := patterns.Env{GOOS: "windows", Home: `C:\Users\u`}
	return patterns.CompileSet(nil, nil, env).Matcher
}

func buildInsightTreeWith(t testing.TB, rules *patterns.Matcher, kids ...ifake) *Tree {
	t.Helper()
	tree := newTreeWith(filepath.Join("C:", "root"), rules)
	tags := map[string]patterns.Tag{}
	for _, r := range tree.Rules() {
		tags[r.ID] = r.Tag
	}
	var add func(parent *Node, kids []ifake)
	add = func(parent *Node, kids []ifake) {
		nodes := make([]*Node, len(kids))
		for i, k := range kids {
			n := newNode(k.name, parent, k.mtime)
			if n.MTime() == 0 {
				n.mtime.Store(insightNow.Add(-24 * time.Hour).Unix())
			}
			if k.dir {
				n.setFlag(flagDir)
			}
			if k.hidden {
				n.setFlag(flagHidden)
			}
			if k.linked {
				n.setFlag(flagLinked)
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
	// The active project (its Cargo.toml changed two days ago) is not
	// listed, nor counted in the group's total.
	if g.Safety != patterns.Rebuildable || g.Count != 1 || g.Size != 200*mb {
		t.Fatalf("group = %+v", g)
	}
	first := g.Findings[0]
	if first.Title != filepath.Join("old-site", "node_modules") || first.Newest != ancient.Unix() || !strings.Contains(first.Note, "3 years ago") {
		t.Fatalf("first = %+v", first)
	}
	if first.Items[0].Role != RoleRedundant || first.Items[1].Role != RoleInfo {
		t.Fatalf("roles = %+v", first.Items)
	}
	// With a longer setting, the old project is not stale either.
	if g := insights(t, tree, InsightOptions{StaleAfter: 4 * 366 * 24 * time.Hour})[InsightStale]; g.Count != 0 {
		t.Fatalf("stale after 4 years = %v", titles(g))
	}
}

func TestInsightVMDisk(t *testing.T) {
	tree := buildInsightTreeWith(t, windowsRules(),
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

// pack is n files of 10 MB each, named prefix0 … prefixN.
func pack(prefix string, n int) []ifake {
	out := make([]ifake, n)
	for i := range out {
		out[i] = ifile(fmt.Sprintf("%s%d", prefix, i), 10*mb)
	}
	return out
}

// TestInsightDuplicatesInSoftware checks the false positives seen on a real
// machine: the same runtime or plugin in two installed programs is not a
// copy to delete.
func TestInsightDuplicatesInSoftware(t *testing.T) {
	jbr := func() ifake { return idir("jbr", ifile("lib.so", 30*mb), ifile("java.exe", 1*mb)) }
	plugin := func() ifake { return idir("vuejs", ifile("vue.jar", 25*mb), ifile("x.jar", 1*mb)) }
	bin := func() ifake { return idir("bin", ifile("cargo.exe", 20*mb), ifile("rustc.exe", 10*mb)) }
	tree := buildInsightTree(t,
		idir("Program Files", idir("WebStorm", jbr()), idir("PyCharm", jbr())),
		idir("JetBrains", idir("PyCharm2026.3", idir("plugins", plugin())), idir("WebStorm2026.3", idir("plugins", plugin()))),
		idir(".cargo", bin()),
		idir("Documents", idir("tools", bin())), // one copy outside: no pair left
		idir("photos", idir("2024", pack("a", 3)...)),
		idir("backup", idir("2024", pack("a", 3)...)),
	)
	g := insights(t, tree, InsightOptions{})[InsightDuplicates]
	// photos and backup are equal (a folder's own name is not compared).
	if g.Count != 1 || g.Findings[0].Title != "photos" {
		t.Fatalf("duplicates = %v", titles(g))
	}
}

// TestInsightDuplicatesOverlap checks that copies inside a reported copy
// do not count again: four copies of texcache each hold the folder 95,
// and a fifth 95 lies elsewhere.
func TestInsightDuplicatesOverlap(t *testing.T) {
	cache := func() ifake {
		return idir("texcache", idir("95", pack("t", 4)...), ifile("index", 5*mb), ifile("meta", 1*mb))
	}
	tree := buildInsightTree(t,
		idir("a", cache()), idir("b", cache()), idir("c", cache()), idir("d", cache()),
		idir("e", idir("old", idir("95", pack("t", 4)...))),
	)
	g := insights(t, tree, InsightOptions{})[InsightDuplicates]
	if g.Count != 2 {
		t.Fatalf("duplicates = %v", titles(g))
	}
	big, small := g.Findings[0], g.Findings[1]
	if big.Title != "a" || big.Count != 4 || big.Size != 3*46*mb {
		t.Fatalf("texcache = %+v", big)
	}
	// The fifth 95 is a copy of the 95 in a texcache copy: one more copy,
	// shown with one of those for reference, not with all four.
	if small.Title != "95" || small.Count != 2 || small.Size != 40*mb || len(small.Items) != 2 || small.Items[1].Role != RoleInfo {
		t.Fatalf("95 = %+v", small)
	}
	if g.Size != big.Size+small.Size || g.Size != 178*mb {
		t.Fatalf("group size = %d", g.Size)
	}
}

// TestInsightVersionsFalsePositives checks folders that look like versions
// by name but are not: runtime variants and bit widths a program needs side
// by side, version folders inside installed software, and bare "old" or
// "backup" folders that only share their kind of name.
func TestInsightVersionsFalsePositives(t *testing.T) {
	old := insightNow.Add(-400 * 24 * time.Hour)
	tree := buildInsightTree(t,
		idir("ollama", idir("lib", // cuda_v12 and cuda_v13 with the same file names
			idir("cuda_v12", ifile("ggml-cuda.dll", 300*mb), ifile("cublas.dll", 100*mb)),
			idir("cuda_v13", ifile("ggml-cuda.dll", 310*mb), ifile("cublas.dll", 100*mb)),
		)),
		idir("rustlib", idir("arch",
			idir("x86", ifile("libstd.rlib", 60*mb), ifile("libcore.rlib", 10*mb)),
			idir("x86_64", ifile("libstd.rlib", 70*mb), ifile("libcore.rlib", 10*mb)),
		)),
		idir("Program Files", idir("Tool", // versions an installed launcher picks from
			idir("app-1.0", ifile("app.exe", 80*mb).at(old)).at(old),
			idir("app-1.1", ifile("app.exe", 85*mb)),
		)),
		idir(".lmstudio", idir("extensions", idir("backends",
			idir("llama.cpp-win-x86_64-avx2-2.39.0", ifile("llama.dll", 100*mb)),
			idir("llama.cpp-win-x86_64-avx2-2.41.0", ifile("llama.dll", 100*mb)),
		))),
		idir("D", // a backup and an unrelated old folder
			idir("Backup", ifile("system.img", 200*mb)),
			idir("old", ifile("game.iso", 180*mb)).at(old),
		),
	)
	if g := insights(t, tree, InsightOptions{})[InsightVersions]; g.Count != 0 {
		t.Fatalf("version groups = %v", titles(g))
	}

	// Bare copy folders with the same contents are reported, but the
	// backup is never marked for moving with the others at once, nor
	// counted as space to free.
	tree = buildInsightTree(t, idir("E",
		idir("Backup", ifile("thesis.tex", 80*mb), ifile("data.csv", 20*mb)).at(old),
		idir("old", ifile("thesis.tex", 79*mb), ifile("data.csv", 20*mb)),
	))
	g := insights(t, tree, InsightOptions{})[InsightVersions]
	if g.Count != 1 {
		t.Fatalf("version groups = %v", titles(g))
	}
	for _, it := range g.Findings[0].Items {
		if it.Role == RoleRedundant {
			t.Fatalf("bare backup marked redundant: %+v", g.Findings[0].Items)
		}
	}
	if g.Findings[0].Size != 0 {
		t.Fatalf("size to free = %d", g.Findings[0].Size)
	}
}

func TestVersionBaseVariants(t *testing.T) {
	for _, name := range []string{"x86_64", "x86", "lib_32", "lib-64", "cuda_v12", "cuda_v13", "rocm-6.1", "vulkan_1", "cpu_avx2", "arm64", "amd64", "i386"} {
		if _, kind := versionBase(name); kind != versionNone {
			t.Errorf("versionBase(%q) = %d, want none", name, kind)
		}
	}
	if base, kind := versionBase("app-2.41.0"); base != "app" || kind != versionNumber {
		t.Errorf("versionBase(app-2.41.0) = %q, %d", base, kind)
	}
}

// TestInsightTinyFilesOrdinary checks that folders of ordinary files, which
// lose a little in every last cluster, are not called heaps of tiny files.
func TestInsightTinyFilesOrdinary(t *testing.T) {
	many := func(n int, size, alloc int64) []ifake {
		out := make([]ifake, n)
		for i := range out {
			out[i] = ifile(fmt.Sprintf("f%06d", i), size).onDisk(alloc)
		}
		return out
	}
	tree := buildInsightTree(t,
		// 50,000 files of 200 KB, 2.5 KB lost each: 125 MB but 1.2%.
		idir("Roaming", many(50_000, 200<<10, 200<<10+2560)...),
		// 20,000 files of 40 KB taking 64 KB each: a third lost.
		idir("thumbs", many(20_000, 40<<10, 64<<10)...),
	)
	g := insights(t, tree, InsightOptions{})[InsightTinyFiles]
	if got := strings.Join(titles(g), ","); got != "thumbs" {
		t.Fatalf("tiny = %s", got)
	}
}

func TestInsightRotatedLogs(t *testing.T) {
	recent := insightNow.Add(-time.Hour)
	tree := buildInsightTree(t, idir("srv",
		ifile("server.log.1", 300*mb).at(recent),
		ifile("server.log", 100*mb).at(recent),
	))
	g := insights(t, tree, InsightOptions{})[InsightLogs]
	notes := map[string]string{}
	for _, f := range g.Findings {
		notes[f.Title] = f.Note
	}
	if strings.Contains(notes["server.log.1"], "still logging") || !strings.Contains(notes["server.log.1"], "rotated") {
		t.Errorf("rotated log note = %q", notes["server.log.1"])
	}
	if !strings.Contains(notes["server.log"], "still logging") {
		t.Errorf("current log note = %q", notes["server.log"])
	}
}

func TestInsightCompressionExclusions(t *testing.T) {
	tree := buildInsightTree(t,
		idir("vms", ifile("dump.csv", 3*gb), ifile("disk.vhdx", 2*gb)),
		idir("db", ifile("export.json", 3*gb), ifile("app.sqlite", 1*gb)),
		idir("game", ifile("assets.dat", 3*gb)),
		idir("text", ifile("big.csv", 2*gb)),
	)
	g := insights(t, tree, InsightOptions{Windows: true})[InsightCompression]
	if got := strings.Join(titles(g), ","); got != "text" {
		t.Fatalf("compression = %s", got)
	}
	cmd := g.Findings[0].Commands[0]
	if !strings.HasPrefix(cmd.Command, `compact /c /s:"`) || !strings.Contains(cmd.Label, "files added to it later") {
		t.Fatalf("command = %+v", cmd)
	}
	if got := compactCommand(`D:\`); got != `compact /c /s:D:\ /i /q` {
		t.Errorf("root command = %s", got)
	}
	if got := compactCommand(`D:\My Data`); got != `compact /c /s:"D:\My Data" /i /q` {
		t.Errorf("command = %s", got)
	}
}

func TestInsightVMDiskAppManaged(t *testing.T) {
	tree := buildInsightTreeWith(t, windowsRules(),
		idir("Docker", idir("wsl", idir("main", ifile("ext4.vhdx", 2*gb).tagged("wsl-disk")))),
		idir("wsl", idir("Ubuntu", ifile("ext4.vhdx", 40*gb).tagged("wsl-disk"))),
	)
	g := insights(t, tree, InsightOptions{Windows: true})[InsightVMDisks]
	if g.Count != 2 {
		t.Fatalf("group = %+v", g)
	}
	for _, f := range g.Findings {
		var all []string
		for _, c := range f.Commands {
			all = append(all, c.Label+": "+c.Command)
		}
		text := strings.Join(all, "\n")
		docker := strings.Contains(f.Items[0].Path, "Docker")
		if docker == strings.Contains(text, "fstrim") {
			t.Errorf("%s: fstrim step = %v:\n%s", f.Title, !docker, text)
		}
		if docker != strings.Contains(text, "docker system prune") {
			t.Errorf("%s: docker step:\n%s", f.Title, text)
		}
		// wsl --manage --compact is not in Microsoft's documentation:
		// only the documented Optimize-VHD and diskpart steps are given.
		if strings.Contains(text, "--compact") || !strings.Contains(text, "Optimize-VHD") || !strings.Contains(text, "compact vdisk") {
			t.Errorf("%s: compaction steps:\n%s", f.Title, text)
		}
	}
}

// Two snapshot folders, the second all hard links of the first (rsnapshot,
// cp -al): not reported as compressed, and deleting a copy frees nothing,
// whichever copy comes first.
func TestInsightHardLinkedTrees(t *testing.T) {
	const mb = 1 << 20
	for _, linkedFirst := range []bool{false, true} {
		a, b := make([]ifake, 0, 300), make([]ifake, 0, 300)
		for i := range 300 {
			n := fmt.Sprintf("f%03d.txt", i)
			a = append(a, ifile(n, 2*mb))
			b = append(b, ifile(n, 2*mb).link())
		}
		snaps := []ifake{idir("snap1", a...), idir("snap2", b...)}
		if linkedFirst {
			snaps = []ifake{idir("snap1", b...), idir("snap2", a...)}
		}
		gs := insights(t, buildInsightTree(t, snaps...), InsightOptions{})
		for _, in := range gs[InsightCompression].Findings {
			t.Errorf("linked first %v: compression finding for %s: %s", linkedFirst, in.Title, in.Note)
		}
		dups := gs[InsightDuplicates].Findings
		if len(dups) != 1 {
			t.Fatalf("linked first %v: %d duplicate findings, want 1", linkedFirst, len(dups))
		}
		if d := dups[0]; d.Alloc != 0 || !strings.Contains(d.Note, "hard links") {
			t.Errorf("linked first %v: duplicate finding alloc %d, note %q; want 0 and a word on hard links", linkedFirst, d.Alloc, d.Note)
		}
	}
}

// The same trees rebuilt from their records, as a snapshot loads them:
// the further hard links keep their flag (RecLinked), so the insights
// match the live scan's.
func TestInsightHardLinkedTreesFromRecords(t *testing.T) {
	const mb = 1 << 20
	a, b := make([]ifake, 0, 300), make([]ifake, 0, 300)
	for i := range 300 {
		n := fmt.Sprintf("f%03d.txt", i)
		a = append(a, ifile(n, 2*mb))
		b = append(b, ifile(n, 2*mb).link())
	}
	live := buildInsightTree(t, idir("snap1", a...), idir("snap2", b...))
	var recs []Record
	if err := live.Export(context.Background(), func(rec *Record) error {
		recs = append(recs, *rec)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	i := 0
	tr, err := Build(live.RootPath, func(rec *Record) error {
		*rec = recs[i]
		i++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	gs := insights(t, tr, InsightOptions{})
	for _, in := range gs[InsightCompression].Findings {
		t.Errorf("compression finding for %s: %s", in.Title, in.Note)
	}
	dups := gs[InsightDuplicates].Findings
	if len(dups) != 1 || dups[0].Alloc != 0 || !strings.Contains(dups[0].Note, "hard links") {
		t.Errorf("duplicate findings %+v, want one of 0 bytes on hard links", dups)
	}
}

// A file allocating nothing though larger than its metadata could hold may
// be an unflagged further hard link (a scan saved before format 1.2); a
// flagged one, a small one or a cloud file is not suspect.
func TestMayHideLinks(t *testing.T) {
	if buildInsightTree(t, idir("d", ifile("a.bin", 1<<20), ifile("b.bin", 1<<20).link(), ifile("small", 600).onDisk(0))).MayHideLinks() {
		t.Error("suspect without an unflagged file allocating nothing")
	}
	if !buildInsightTree(t, idir("d", ifile("a.bin", 1<<20), ifile("b.bin", 1<<20).onDisk(0))).MayHideLinks() {
		t.Error("not suspect with an unflagged file allocating nothing")
	}
}
