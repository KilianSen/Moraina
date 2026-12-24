package scan

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

// scanned scans root with opts and waits until every worker returned.
func scanned(t *testing.T, root string, opts Options) *Scan {
	t.Helper()
	s, err := Start(root, 1, opts)
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	return s
}

// children returns the rows directly below the root, by name.
func children(s *Scan) map[string]Item {
	out := map[string]Item{}
	rows := s.Tree.Rows(map[uint32]bool{0: true}, ModeSize, 1000)
	for i := 1; i < len(rows); i++ {
		out[rows[i].Name] = rows[i]
	}
	return out
}

// mklink makes a symbolic link, or on Windows without developer mode a
// junction, at link pointing to the folder target.
func mklink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS != "windows" || exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", link, target).Run() != nil {
			t.Skipf("cannot create a link: %v", err)
		}
	}
}

func TestExclude(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "keep.txt"), 100)
	write(t, filepath.Join(root, "node_modules", "pkg", "index.js"), 5_000)
	write(t, filepath.Join(root, "a.tmp"), 7_000)
	write(t, filepath.Join(root, "sub", "B.TMP"), 9_000)
	write(t, filepath.Join(root, "sub", "skipme", "x.bin"), 11_000)
	write(t, filepath.Join(root, "sub", "skipme.txt"), 13)

	x := NewExcluder([]string{"node_modules", "*.tmp", filepath.Join(root, "sub", "skipme"), " ", "relative/path"})
	s := scanned(t, root, Options{Exclude: x})
	p := s.Progress()
	wantBytes := int64(100 + 13)
	if runtime.GOOS == "linux" {
		wantBytes += 9_000 // B.TMP: names are case-sensitive on Linux
	}
	if p.Bytes != wantBytes {
		t.Fatalf("bytes = %d, want %d", p.Bytes, wantBytes)
	}
	if p.Dirs != 1 { // sub; the excluded folders are not counted
		t.Fatalf("dirs = %d, want 1", p.Dirs)
	}
	kids := children(s)
	if _, ok := kids["a.tmp"]; ok {
		t.Error("an excluded file is listed")
	}
	nm, ok := kids["node_modules"]
	if !ok || !nm.Excluded || !nm.IsDir || nm.Size != 0 || nm.HasChildren {
		t.Errorf("node_modules row = %+v, want an excluded folder without size", nm)
	}
	subID := kids["sub"].ID
	rows := s.Tree.Rows(map[uint32]bool{0: true, subID: true}, ModeSize, 1000)
	var sawSkip bool
	for _, r := range rows {
		if r.Name == "skipme" {
			sawSkip = r.Excluded && r.Size == 0
		}
	}
	if !sawSkip {
		t.Errorf("sub/skipme not shown as excluded: %+v", rows)
	}
	// Removing an excluded folder takes nothing from the counts.
	if err := s.Remove(nm.ID); err != nil {
		t.Fatal(err)
	}
	if r := s.Tree.Root; r.dirs.Load() != 1 || r.Size() != wantBytes {
		t.Errorf("after removing the excluded folder: dirs %d size %d", r.dirs.Load(), r.Size())
	}
}

func TestExcluderMatch(t *testing.T) {
	x := NewExcluder([]string{"*.log", "build?", "a*b*c", "~$*"})
	for name, want := range map[string]bool{
		"x.log": true, ".log": true, "x.logs": false,
		"build1": true, "build": false, "build12": false,
		"abc": true, "aXbYc": true, "aXbY": false, "acb": false,
		"~$doc.docx": true, "doc.docx": false,
	} {
		if got := x.match(nil, name); got != want {
			t.Errorf("match(%q) = %v, want %v", name, got, want)
		}
	}
	if NewExcluder([]string{"", "  "}) != nil {
		t.Error("an empty list should give nil")
	}
	if n := testing.AllocsPerRun(100, func() { x.match(nil, "SomeFile.TXT") }); n != 0 {
		t.Errorf("match allocates %v times", n)
	}
}

func TestFollowLinks(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	write(t, filepath.Join(root, "sub", "r.bin"), 1_000)
	write(t, filepath.Join(outside, "o.bin"), 2_000)
	mklink(t, outside, filepath.Join(root, "out"))                      // followed
	mklink(t, outside, filepath.Join(root, "out2"))                     // the same target again: not followed
	mklink(t, filepath.Join(root, "sub"), filepath.Join(root, "inner")) // inside the root: counted there
	mklink(t, root, filepath.Join(outside, "back"))                     // back into the root: not followed
	mklink(t, outside, filepath.Join(outside, "self"))                  // a loop: not followed

	off := scanned(t, root, Options{})
	if p := off.Progress(); p.Bytes != 1_000 {
		t.Fatalf("without following: bytes = %d, want 1000", p.Bytes)
	}

	s := scanned(t, root, Options{FollowLinks: true})
	if p := s.Progress(); p.Bytes != 3_000 || p.Done != true {
		t.Fatalf("following: progress = %+v, want 3000 bytes (each file once)", p)
	}
	kids := children(s)
	followed := 0
	for _, name := range []string{"out", "out2"} {
		k := kids[name]
		if !k.Link {
			t.Errorf("%s row = %+v, want a link", name, k)
		}
		if k.Followed {
			followed++
			if !k.IsDir || k.Size != 2_000 || !k.HasChildren {
				t.Errorf("followed row = %+v", k)
			}
		}
	}
	if followed != 1 {
		t.Errorf("%d of out and out2 followed, want 1", followed)
	}
	if in := kids["inner"]; in.Followed || !in.Link {
		t.Errorf("inner = %+v, want an unfollowed link", in)
	}
	// TopFiles sees the followed file once.
	top := s.Tree.TopFiles(0, 10, ModeSize)
	names := make([]string, 0, len(top))
	for _, f := range top {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"o.bin", "r.bin"}) {
		t.Errorf("top files = %v", names)
	}
}

func TestHidden(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "seen.bin"), 1_000)
	write(t, filepath.Join(root, ".secret.bin"), 4_000)
	write(t, filepath.Join(root, ".cfg", "inner.bin"), 3_000)
	hide(t, filepath.Join(root, ".secret.bin"))
	hide(t, filepath.Join(root, ".cfg"))

	for _, std := range []bool{false, true} {
		s := scanned(t, root, Options{StdLister: std})
		kids := children(s)
		if !kids[".secret.bin"].Hidden || !kids[".cfg"].Hidden || kids["seen.bin"].Hidden {
			t.Fatalf("std=%v: hidden flags wrong: %+v", std, kids)
		}
		s.Tree.SetShowHidden(false)
		kids = children(s)
		if len(kids) != 1 || kids["seen.bin"].ID == 0 {
			t.Errorf("std=%v: rows with hidden off = %+v", std, kids)
		}
		if top := s.Tree.TopFiles(0, 10, ModeSize); len(top) != 1 || top[0].Name != "seen.bin" {
			t.Errorf("std=%v: top files = %+v", std, top)
		}
		if tm := s.Tree.Treemap(0, ModeSize); len(tm.C) != 1 || tm.V != 8_000 {
			t.Errorf("std=%v: treemap = %+v (root %d)", std, tm.C, tm.V)
		}
		if s.Tree.Root.Size() != 8_000 {
			t.Errorf("std=%v: hidden files left the totals: %d", std, s.Tree.Root.Size())
		}
		s.Tree.SetShowHidden(true)
		if len(children(s)) != 3 {
			t.Errorf("std=%v: hidden items stay hidden after showing them again", std)
		}
	}
}

func TestWorkers(t *testing.T) {
	root := t.TempDir()
	for i := range 20 {
		write(t, filepath.Join(root, string(rune('a'+i)), "f"), 10)
	}
	one := scanned(t, root, Options{Workers: 1})
	auto := scanned(t, root, Options{})
	if one.opts.Workers != 1 || auto.opts.Workers < 8 {
		t.Fatalf("workers = %d and %d", one.opts.Workers, auto.opts.Workers)
	}
	if one.Progress().Bytes != 200 || auto.Progress().Bytes != 200 {
		t.Fatal("worker count changed the result")
	}
}

func TestCleanupWithAndLookup(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{"a", "b"} {
		write(t, filepath.Join(root, p, "package.json"), 10)
		write(t, filepath.Join(root, p, "package-lock.json"), 10)
		write(t, filepath.Join(root, p, "node_modules", "x.js"), 1_000)
	}
	s := scanned(t, root, Options{})
	aID, ok := s.Tree.Lookup(filepath.Join(root, "a", "node_modules"))
	if !ok {
		t.Fatal("Lookup did not find a/node_modules")
	}
	if _, ok := s.Tree.Lookup(filepath.Join(root, "nope")); ok {
		t.Error("Lookup found a missing path")
	}
	if _, ok := s.Tree.Lookup(filepath.Dir(root)); ok {
		t.Error("Lookup found a path outside the root")
	}
	if id, ok := s.Tree.Lookup(root); !ok || id != 0 {
		t.Error("Lookup of the root")
	}
	now := time.Now()
	all := s.Tree.CleanupWith(0, ModeSize, now, CleanupOptions{})
	if len(all) != 1 || all[0].Count != 2 || all[0].Stale != 0 {
		t.Fatalf("groups = %+v", all)
	}
	skipped := s.Tree.CleanupWith(0, ModeSize, now, CleanupOptions{Skip: map[uint32]bool{aID: true}})
	if len(skipped) != 1 || skipped[0].Count != 1 || skipped[0].Size != 1_000 {
		t.Fatalf("with a/node_modules ignored: %+v", skipped)
	}
	// A year from now, with a threshold of 11 months, both are stale; with
	// 13 months neither is.
	later := now.AddDate(1, 0, 0)
	month := 30 * 24 * time.Hour
	if g := s.Tree.CleanupWith(0, ModeSize, later, CleanupOptions{StaleAfter: 11 * month}); g[0].Stale != 2 {
		t.Errorf("stale after 11 months = %d", g[0].Stale)
	}
	if g := s.Tree.CleanupWith(0, ModeSize, later, CleanupOptions{StaleAfter: 13 * month}); g[0].Stale != 0 {
		t.Errorf("stale after 13 months = %d", g[0].Stale)
	}
}

// TestFollowLinksNested: a link whose target holds a target already
// followed is followed without counting that one again.
func TestFollowLinksNested(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	write(t, filepath.Join(outside, "sub", "in.bin"), 1_000)
	write(t, filepath.Join(outside, "o.bin"), 2_000)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	mklink(t, filepath.Join(outside, "sub"), filepath.Join(root, "a")) // followed first
	mklink(t, outside, filepath.Join(root, "b"))                       // holds a's target

	s := scanned(t, root, Options{FollowLinks: true})
	if p := s.Progress(); p.Files != 2 || p.Bytes != 3_000 {
		t.Fatalf("progress = %+v, want 2 files, 3000 bytes (each once)", p)
	}
	kids := children(s)
	if !kids["a"].Followed || !kids["b"].Followed {
		t.Errorf("rows = %+v, want both followed", kids)
	}
	// A refresh of b's target keeps sub where it is counted.
	if _, err := s.Refresh([]Dirty{{Path: filepath.Join(root, "b"), Subtree: true}}); err != nil {
		t.Fatal(err)
	}
	if p := s.Tree.Root.Size(); p != 3_000 {
		t.Errorf("after a refresh: %d bytes, want 3000", p)
	}
}

// A link is not followed where the scan would not descend: into a kernel
// filesystem, a bind mount, or a folder inside one.
func TestFollowOffLimits(t *testing.T) {
	sep := string(filepath.Separator)
	proc, bind := sep+"proc", filepath.Join(sep+"srv", "bind")
	s := &Scan{pseudo: map[string]bool{proc: true, sep + "mnt": false}, binds: map[string]bool{bind: true}}
	for path, want := range map[string]bool{
		proc:                                 true,
		filepath.Join(proc, "self", "fd"):    true,
		bind:                                 true,
		filepath.Join(bind, "x"):             true,
		filepath.Join(sep+"mnt", "data"):     false,
		filepath.Join(sep+"srv", "bindings"): false,
		sep:                                  false,
	} {
		if got := s.offLimits(path); got != want {
			t.Errorf("offLimits(%s) = %v, want %v", path, got, want)
		}
	}
}
