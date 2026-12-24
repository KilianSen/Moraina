package scan

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// nodeState is what a refresh must get right about a node.
type nodeState struct {
	dir                      bool
	size, alloc, files, dirs int64
	flags                    uint32
}

// treeState maps the relative path of every node in the tree to its state.
func treeState(t *testing.T, tr *Tree) map[string]nodeState {
	t.Helper()
	tr.mu.RLock()
	defer tr.mu.RUnlock()
	out := map[string]nodeState{}
	const kinds = flagDir | flagLink | flagMount | flagCloud | flagHidden | flagExcluded | flagErr
	var walk func(n *Node, rel string)
	walk = func(n *Node, rel string) {
		if n.has(flagRemoved) {
			t.Errorf("%s: removed node still in its parent's children", rel)
		}
		out[rel] = nodeState{n.IsDir(), n.size.Load(), n.alloc.Load(), n.files.Load(), n.dirs.Load(), n.flags.Load() & kinds}
		for _, c := range n.children {
			walk(c, rel+"/"+c.Name)
		}
	}
	walk(tr.Root, ".")
	return out
}

// scanDone scans root and waits for the scan to finish.
func scanDone(t *testing.T, root string, opts Options) *Scan {
	t.Helper()
	s, err := Start(root, 1, opts)
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	return s
}

// sameAsRescan checks that the tree of s is what a new scan finds.
func sameAsRescan(t *testing.T, s *Scan, opts Options) {
	t.Helper()
	fresh := scanDone(t, s.Tree.RootPath, opts)
	got, want := treeState(t, s.Tree), treeState(t, fresh.Tree)
	for _, k := range slices.Sorted(maps.Keys(want)) {
		if g, ok := got[k]; !ok {
			t.Errorf("%s: missing after refresh, want %+v", k, want[k])
		} else if g != want[k] {
			t.Errorf("%s: %+v after refresh, rescan has %+v", k, g, want[k])
		}
	}
	for _, k := range slices.Sorted(maps.Keys(got)) {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: in the tree after refresh, not on disk", k)
		}
	}
	gp, fp := s.Progress(), fresh.Progress()
	if gp.Files != fp.Files || gp.Dirs != fp.Dirs || gp.Bytes != fp.Bytes {
		t.Errorf("progress %d files %d dirs %d bytes, rescan %d %d %d", gp.Files, gp.Dirs, gp.Bytes, fp.Files, fp.Dirs, fp.Bytes)
	}
}

// idOf returns the ID of the node at the relative path rel ("a/b").
func idOf(t *testing.T, tr *Tree, rel string) uint32 {
	t.Helper()
	id, ok := tr.Lookup(filepath.Join(tr.RootPath, filepath.FromSlash(rel)))
	if !ok {
		t.Fatalf("%s not in the tree", rel)
	}
	return id
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestRefresh(t *testing.T) {
	root := t.TempDir()
	j := func(p ...string) string { return filepath.Join(append([]string{root}, p...)...) }
	write(t, j("keep", "same.bin"), 1000)
	write(t, j("keep", "grow.bin"), 1000)
	write(t, j("keep", "gone.bin"), 5000)
	write(t, j("keep", "old-name.txt"), 300)
	write(t, j("olddir", "inner", "x.bin"), 7000)
	write(t, j("becomes-dir"), 10)
	write(t, j("untouched", "u.bin"), 4000)
	opts := Options{Workers: 4}
	s := scanDone(t, root, opts)
	tr := s.Tree
	sameID := idOf(t, tr, "keep/same.bin")
	growID := idOf(t, tr, "keep/grow.bin")
	keepID := idOf(t, tr, "keep")
	untouchedID := idOf(t, tr, "untouched/u.bin")
	goneID := idOf(t, tr, "keep/gone.bin")
	oldDirID := idOf(t, tr, "olddir")

	write(t, j("keep", "grow.bin"), 9000)
	write(t, j("keep", "new.bin"), 2500)
	if err := os.Remove(j("keep", "gone.bin")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(j("keep", "old-name.txt"), j("keep", "new-name.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(j("olddir"), j("newdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(j("becomes-dir")); err != nil {
		t.Fatal(err)
	}
	write(t, j("becomes-dir", "f.bin"), 600)
	write(t, j("fresh", "a", "b", "c", "deep.bin"), 1234)
	write(t, j("fresh", "a", "side.bin"), 99)

	res, err := s.Refresh([]Dirty{{Path: j("keep")}, {Path: root}, {Path: j("fresh", "a", "b")}})
	if err != nil {
		t.Fatal(err)
	}
	sameAsRescan(t, s, opts)
	for name, id := range map[string]uint32{"same.bin": sameID, "grow.bin": growID, "keep": keepID, "u.bin": untouchedID} {
		if tr.Get(id) == nil {
			t.Errorf("%s lost its ID %d", name, id)
		}
	}
	if got := idOf(t, tr, "keep/grow.bin"); got != growID {
		t.Errorf("grow.bin has ID %d, want %d", got, growID)
	}
	if tr.Get(goneID) != nil || tr.Get(oldDirID) != nil {
		t.Error("removed nodes are still found by ID")
	}
	if !slices.Contains(res.Removed, goneID) || !slices.Contains(res.Removed, oldDirID) {
		t.Errorf("Removed = %v, want %d and %d in it", res.Removed, goneID, oldDirID)
	}
	if !slices.Contains(res.Changed, growID) || !slices.Contains(res.Changed, keepID) || slices.Contains(res.Changed, untouchedID) {
		t.Errorf("Changed = %v: want grow.bin and keep, not u.bin", res.Changed)
	}
	if slices.Contains(res.Changed, tr.Root.ID) {
		t.Error("Changed lists the root")
	}
	if res.Version != 1 || s.Version() != 1 {
		t.Errorf("version = %d/%d, want 1", res.Version, s.Version())
	}
	if got := tr.Nearest(oldDirID); got != tr.Root.ID {
		t.Errorf("Nearest(olddir) = %d, want the root", got)
	}

	// Nothing changed: no new version.
	res, err = s.Refresh([]Dirty{{Path: j("keep")}, {Path: root, Subtree: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed)+len(res.Removed) != 0 || res.Version != 1 {
		t.Errorf("refresh without changes: %+v", res)
	}
}

// TestRefreshSubtree is what an overflow does: list everything below a
// folder again.
func TestRefreshSubtree(t *testing.T) {
	root := t.TempDir()
	for i := range 20 {
		write(t, filepath.Join(root, fmt.Sprintf("d%d", i%4), fmt.Sprintf("s%d", i%3), fmt.Sprintf("f%d.bin", i)), 100*i)
	}
	opts := Options{Workers: 4}
	s := scanDone(t, root, opts)
	stable := idOf(t, s.Tree, "d1/s1/f13.bin")
	for i := range 20 {
		p := filepath.Join(root, fmt.Sprintf("d%d", i%4), fmt.Sprintf("s%d", i%3), fmt.Sprintf("f%d.bin", i))
		switch i % 4 {
		case 0:
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		case 2:
			write(t, p, 50_000+i)
		}
	}
	write(t, filepath.Join(root, "d3", "new", "n.bin"), 777)
	if err := os.RemoveAll(filepath.Join(root, "d1", "s0")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh([]Dirty{{Path: filepath.Join(root, "d1"), Subtree: true}, {Path: root, Subtree: true}}); err != nil {
		t.Fatal(err)
	}
	sameAsRescan(t, s, opts)
	if got := idOf(t, s.Tree, "d1/s1/f13.bin"); got != stable {
		t.Errorf("unchanged file got ID %d, had %d", got, stable)
	}
}

func TestRefreshOptions(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "proj", "main.go"), 100)
	write(t, filepath.Join(root, "proj", "keep.tmp"), 100)
	opts := Options{Workers: 2, Exclude: NewExcluder([]string{"*.tmp", "skipme"})}
	s := scanDone(t, root, opts)

	write(t, filepath.Join(root, "proj", "more.tmp"), 5000)                    // excluded file
	write(t, filepath.Join(root, "proj", "skipme", "big.bin"), 9000)           // excluded folder
	write(t, filepath.Join(root, "proj", "node_modules", "pkg", "i.js"), 3000) // a cleanup match
	write(t, filepath.Join(root, "proj", "package.json"), 10)
	if _, err := s.Refresh([]Dirty{{Path: filepath.Join(root, "proj")}}); err != nil {
		t.Fatal(err)
	}
	sameAsRescan(t, s, opts)
	if _, ok := s.Tree.Lookup(filepath.Join(root, "proj", "more.tmp")); ok {
		t.Error("an excluded file was added")
	}
	nm, ok := s.Tree.Node(idOf(t, s.Tree, "proj/node_modules"))
	if !ok || nm.Tag == 0 {
		t.Errorf("node_modules: %+v, want a cleanup tag", nm)
	}
	sk, _ := s.Tree.Node(idOf(t, s.Tree, "proj/skipme"))
	if !sk.Excluded || sk.Size != 0 {
		t.Errorf("skipme: %+v, want excluded without size", sk)
	}
}

func TestRefreshIgnoresWhatScanSkipped(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "ex", "a.bin"), 10)
	opts := Options{Workers: 2, Exclude: NewExcluder([]string{"ex"})}
	s := scanDone(t, root, opts)
	write(t, filepath.Join(root, "ex", "b.bin"), 10)
	res, err := s.Refresh([]Dirty{{Path: filepath.Join(root, "ex")}, {Path: filepath.Dir(root)}, {Path: filepath.Join(root, "ex", "sub"), Subtree: true}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Listed != 0 || len(res.Changed) != 0 {
		t.Errorf("refresh inside an excluded folder: %+v", res)
	}
}

func TestRefreshNotLive(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.bin"), 10)
	s := scanDone(t, root, Options{})
	loaded := Loaded(s.Tree, 2, s.Progress(), nil, &Origin{File: "x"})
	if _, err := loaded.Refresh([]Dirty{{Path: root}}); !errors.Is(err, ErrNotLive) {
		t.Errorf("snapshot: err = %v, want ErrNotLive", err)
	}
	if _, err := loaded.Live(LiveOptions{}); !errors.Is(err, ErrNotLive) {
		t.Errorf("snapshot Live: err = %v, want ErrNotLive", err)
	}

	block := make(chan struct{})
	slow, err := Start(root, 3, Options{list: func(p string, v *volInfo) ([]entry, error) {
		<-block
		return listDir(p, v)
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := slow.Refresh([]Dirty{{Path: root}}); !errors.Is(err, ErrScanning) {
		t.Errorf("running: err = %v, want ErrScanning", err)
	}
	slow.Cancel()
	close(block)
	<-slow.Idle()
	if _, err := slow.Refresh([]Dirty{{Path: root}}); !errors.Is(err, ErrNotLive) {
		t.Errorf("stopped: err = %v, want ErrNotLive", err)
	}

	s.Cancel() // a new scan replaced it
	if _, err := s.Refresh([]Dirty{{Path: root}}); err == nil {
		t.Error("refresh of a cancelled scan succeeded")
	}
}

// TestRefreshWithRemove checks that a file Remove took away (moved to the
// trash) does not come back from a listing read before.
func TestRefreshWithRemove(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "d", "victim.bin"), 1000)
	write(t, filepath.Join(root, "d", "other.bin"), 1000)
	listed := make(chan struct{})
	resume := make(chan struct{})
	var once sync.Once
	opts := Options{Workers: 2}
	s := scanDone(t, root, opts)
	victim := idOf(t, s.Tree, "d/victim.bin")
	// From now on the first listing of d waits until Remove ran.
	s.opts.list = func(p string, v *volInfo) ([]entry, error) {
		out, err := listDir(p, v)
		if strings.HasSuffix(p, "d") {
			once.Do(func() {
				close(listed)
				<-resume
			})
		}
		return out, err
	}
	done := make(chan error)
	go func() {
		_, err := s.Refresh([]Dirty{{Path: filepath.Join(root, "d")}})
		done <- err
	}()
	<-listed
	if err := os.Remove(filepath.Join(root, "d", "victim.bin")); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(victim); err != nil {
		t.Fatal(err)
	}
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Tree.Lookup(filepath.Join(root, "d", "victim.bin")); ok {
		t.Error("a removed file came back")
	}
	s.opts.list = listDir
	sameAsRescan(t, s, opts)
}

// TestRefreshDuringQueries runs refreshes while queries walk the tree; run
// with -race.
func TestRefreshDuringQueries(t *testing.T) {
	root := t.TempDir()
	for i := range 200 {
		write(t, filepath.Join(root, fmt.Sprintf("d%d", i%10), fmt.Sprintf("f%d.bin", i)), i*10)
	}
	opts := Options{Workers: 4}
	s := scanDone(t, root, opts)
	tr := s.Tree
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				all := map[uint32]bool{}
				for _, r := range tr.Rows(map[uint32]bool{0: true}, ModeSize, 2000) {
					all[r.ID] = true
				}
				tr.Rows(all, ModeAlloc, 50)
				tr.Treemap(0, ModeSize)
				tr.TopFiles(0, 20, ModeSize)
				tr.Extensions(0, ModeSize)
				tr.Cleanup(0, ModeSize, time.Now())
			}
		})
	}
	for round := range 30 {
		d := filepath.Join(root, fmt.Sprintf("d%d", round%10))
		write(t, filepath.Join(d, fmt.Sprintf("r%d.bin", round)), 100+round)
		write(t, filepath.Join(d, fmt.Sprintf("sub%d", round), "x.bin"), 50)
		if round%3 == 0 {
			if err := os.Remove(filepath.Join(d, fmt.Sprintf("f%d.bin", round))); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		if _, err := s.Refresh([]Dirty{{Path: d}}); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
	sameAsRescan(t, s, opts)
}

// TestRefreshMTimeRace refreshes files whose times change while TopFiles,
// DupCandidates and Search read them: a node's time is written under the
// tree's lock but read after it (run with -race).
func TestRefreshMTimeRace(t *testing.T) {
	root := t.TempDir()
	const n = 8
	for i := range n {
		write(t, filepath.Join(root, fmt.Sprintf("f%d.bin", i)), 2048)
	}
	s := scanDone(t, root, Options{})
	done := make(chan struct{})
	var last atomic.Int64
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(done)
		base := time.Now().Add(-time.Hour)
		for round := range 20 {
			for i := range n {
				ts := base.Add(time.Duration(round*n+i) * time.Second)
				if err := os.Chtimes(filepath.Join(root, fmt.Sprintf("f%d.bin", i)), ts, ts); err != nil {
					t.Error(err)
					return
				}
				last.Store(ts.Unix())
			}
			if _, err := s.Refresh([]Dirty{{Path: root}}); err != nil {
				t.Error(err)
				return
			}
		}
	})
	for range 3 {
		wg.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
				}
				var sum int64
				for _, f := range s.Tree.TopFiles(s.Tree.Root.ID, n, ModeSize) {
					sum += f.MTime
				}
				for _, f := range s.Tree.DupCandidates(s.Tree.Root.ID, 1) {
					sum += f.MTime
				}
				res, err := s.Tree.Search(context.Background(), SearchRequest{Query: "*.bin", Sort: "date"}, time.Now())
				if err != nil {
					t.Error(err)
					return
				}
				for _, it := range res.Items {
					sum += it.MTime
				}
				if sum == 0 {
					t.Error("no times read")
					return
				}
			}
		})
	}
	wg.Wait()
	newest := slices.MaxFunc(s.Tree.TopFiles(s.Tree.Root.ID, n, ModeSize), func(a, b FileItem) int { return cmp.Compare(a.MTime, b.MTime) })
	if newest.MTime != last.Load() {
		t.Fatalf("newest file at %d after the refreshes, want %d", newest.MTime, last.Load())
	}
}

// A followed link that points elsewhere after a refresh shows the new
// target's contents, and its target survives a snapshot round trip.
func TestRefreshFollowedRetarget(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	one, two := filepath.Join(base, "one"), filepath.Join(base, "two")
	write(t, filepath.Join(root, "r.bin"), 10)
	write(t, filepath.Join(one, "a.bin"), 1_000)
	write(t, filepath.Join(two, "b.bin"), 3_000)
	link := filepath.Join(root, "l")
	mklink(t, one, link)
	opts := Options{FollowLinks: true}
	s := scanDone(t, root, opts)
	if got := s.Tree.Root.Size(); got != 1_010 {
		t.Fatalf("before: root %d, want 1010", got)
	}
	id, _ := s.Tree.Lookup(link)
	before := s.Tree.linkTargets[id]
	if before == "" {
		t.Fatal("no target recorded for the followed link")
	}
	var recs []Record
	if err := s.Tree.Export(t.Context(), func(rec *Record) error { recs = append(recs, *rec); return nil }); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(recs, func(r Record) bool { return r.Name == "l" && r.LinkTarget == before }) {
		t.Errorf("the export dropped the followed link's target")
	}

	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	mklink(t, two, link)
	if _, err := s.Refresh([]Dirty{{Path: root}}); err != nil {
		t.Fatal(err)
	}
	if got := s.Tree.Root.Size(); got != 3_010 {
		t.Errorf("after retargeting: root %d, want 3010", got)
	}
	if _, ok := s.Tree.Lookup(filepath.Join(link, "b.bin")); !ok {
		t.Error("the new target's file is not shown")
	}
	if _, ok := s.Tree.Lookup(filepath.Join(link, "a.bin")); ok {
		t.Error("the old target's file is still shown")
	}
	s.Tree.mu.RLock()
	defer s.Tree.mu.RUnlock()
	if _, ok := s.Tree.linkTargets[id]; ok {
		t.Error("the replaced link's target is still recorded")
	}
}

// A file whose allocation changes while its size and time stay (a cloud
// file freed or downloaded, a file compressed) gets the new allocation.
func TestRefreshAllocOnlyChange(t *testing.T) {
	root := t.TempDir()
	var mu sync.Mutex
	ents := []entry{
		{name: "local.bin", size: 1 << 20, alloc: 1 << 20, mtime: 1000},
		{name: "online.bin", size: 1 << 20, alloc: 0, mtime: 1000, cloud: true},
		{name: "plain.bin", size: 1 << 20, alloc: 1 << 20, mtime: 1000},
		{name: "link.bin", size: 1 << 20, alloc: 0, mtime: 1000, nlink: 2, linked: true},
	}
	list := func(string, *volInfo) ([]entry, error) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(ents), nil
	}
	s, err := Start(root, 1, Options{Workers: 1, list: list})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	if got := s.Tree.Root.Alloc(); got != 2<<20 {
		t.Fatalf("alloc after scan %d", got)
	}
	mu.Lock()
	ents[0].alloc, ents[0].cloud = 0, true      // freed: now online-only
	ents[1].alloc, ents[1].cloud = 1<<20, false // downloaded
	ents[2].alloc = 4096                        // compressed
	ents[3].alloc = 1 << 20                     // a further link: still counted elsewhere
	mu.Unlock()
	if _, err := s.Refresh([]Dirty{{Path: root}}); err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"local.bin": 0, "online.bin": 1 << 20, "plain.bin": 4096, "link.bin": 0}
	for _, c := range s.Tree.Root.children {
		if c.Alloc() != want[c.Name] {
			t.Errorf("%s: alloc %d, want %d", c.Name, c.Alloc(), want[c.Name])
		}
	}
	if got, want := s.Tree.Root.Alloc(), int64(1<<20+4096); got != want {
		t.Errorf("root alloc %d after refresh, want %d", got, want)
	}
	if got := s.Progress().Alloc; got != 1<<20+4096 {
		t.Errorf("progress alloc %d", got)
	}
}

// Hard links and live refresh: new links of data counted already add no
// allocation; when the link carrying the allocation goes while another
// stays, the other takes it over (Remove too); totals match a rescan.
func TestRefreshHardLinks(t *testing.T) {
	root := t.TempDir()
	j := func(p ...string) string { return filepath.Join(append([]string{root}, p...)...) }
	const mib = 1 << 20
	write(t, j("a.bin"), mib)
	if err := os.Link(j("a.bin"), j("b.bin")); err != nil {
		t.Skip(err)
	}
	write(t, j("single.bin"), mib)
	s := scanDone(t, root, Options{})
	alloc := func() int64 { return scanDone(t, root, Options{}).Tree.Root.Alloc() }
	check := func(step string) {
		t.Helper()
		if got, want := s.Tree.Root.Alloc(), alloc(); got != want {
			t.Errorf("%s: alloc %d after refresh, %d by rescan", step, got, want)
		}
		if got := s.Progress().Alloc; got != s.Tree.Root.Alloc() {
			t.Errorf("%s: progress alloc %d, root %d", step, got, s.Tree.Root.Alloc())
		}
		checkTotals(t, s.Tree.Root)
	}
	refresh := func(dirs ...string) {
		t.Helper()
		d := make([]Dirty, 0, len(dirs))
		for _, p := range dirs {
			d = append(d, Dirty{Path: p})
		}
		if _, err := s.Refresh(d); err != nil {
			t.Fatal(err)
		}
	}

	// A new folder of links to data counted already (pnpm, WinSxS), and a
	// new link to a file that had one name at the scan.
	mkdir(t, j("store"))
	for _, n := range []string{"l1.bin", "l2.bin", "l3.bin"} {
		if err := os.Link(j("a.bin"), j("store", n)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(j("single.bin"), j("single-link.bin")); err != nil {
		t.Fatal(err)
	}
	refresh(root)
	check("new links")

	// The link carrying the allocation is deleted; the data stays.
	carrier := func() string {
		t.Helper()
		var name string
		s.Tree.mu.RLock()
		defer s.Tree.mu.RUnlock()
		var walk func(n *Node, rel string)
		walk = func(n *Node, rel string) {
			for _, c := range n.children {
				switch {
				case c.IsDir():
					walk(c, filepath.Join(rel, c.Name))
				case c.Alloc() > 0 && strings.HasPrefix(c.Name, "l") || c.Name == "a.bin" || c.Name == "b.bin":
					if c.Alloc() > 0 {
						name = filepath.Join(rel, c.Name)
					}
				}
			}
		}
		walk(s.Tree.Root, "")
		return name
	}
	first := carrier()
	if first == "" {
		t.Fatal("no node carries the linked data")
	}
	if err := os.Remove(j(first)); err != nil {
		t.Fatal(err)
	}
	refresh(filepath.Dir(j(first)))
	check("carrier deleted")

	// Trashed through the app: Remove, then the refresh that sees it gone.
	second := carrier()
	if second == "" {
		t.Fatal("the data was not handed to another link")
	}
	id := idOf(t, s.Tree, filepath.ToSlash(second))
	if err := os.Remove(j(second)); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(id); err != nil {
		t.Fatal(err)
	}
	refresh(filepath.Dir(j(second)))
	check("carrier removed")

	// Every link gone, then a new file in its place: counted in full.
	for _, p := range []string{"a.bin", "b.bin", "store/l1.bin", "store/l2.bin", "store/l3.bin"} {
		_ = os.Remove(j(filepath.FromSlash(p)))
	}
	refresh(root, j("store"))
	check("all links deleted")
	write(t, j("store", "l1.bin"), mib)
	if err := os.Link(j("store", "l1.bin"), j("store", "l2.bin")); err != nil {
		t.Fatal(err)
	}
	refresh(j("store"))
	check("new linked file")
}

// A refresh of a whole subtree (a watcher overflow) lists folders several
// at a time, as the scan does, and ends up where a rescan does.
func TestRefreshSubtreeParallel(t *testing.T) {
	root := t.TempDir()
	for i := range 4 {
		for k := range 6 {
			write(t, filepath.Join(root, fmt.Sprintf("d%d", i), fmt.Sprintf("s%d", k), "f.bin"), 100)
		}
	}
	var busy, most atomic.Int32
	var slow atomic.Bool
	list := func(path string, v *volInfo) ([]entry, error) {
		if slow.Load() {
			n := busy.Add(1)
			defer busy.Add(-1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			time.Sleep(20 * time.Millisecond)
		}
		return listDir(path, v)
	}
	opts := Options{Workers: 4, list: list}
	s := scanDone(t, root, opts)
	for i := range 4 {
		write(t, filepath.Join(root, fmt.Sprintf("d%d", i), "s0", "f.bin"), 5000)
		write(t, filepath.Join(root, fmt.Sprintf("d%d", i), "s5", "new.bin"), 7)
	}
	slow.Store(true)
	res, err := s.Refresh([]Dirty{{Path: root, Subtree: true}})
	if err != nil {
		t.Fatal(err)
	}
	slow.Store(false)
	if res.Listed != 1+4+24 {
		t.Errorf("listed %d folders, want 29", res.Listed)
	}
	if most.Load() < 2 {
		t.Errorf("at most %d folder listed at a time", most.Load())
	}
	sameAsRescan(t, s, Options{Workers: 4})
}

// The counts of folders that could not be read (Progress.Errors, Denied,
// DeniedPaths) follow a live refresh: a folder readable again or gone is
// taken off, a folder newly unreadable is added.
func TestRefreshErrorCounts(t *testing.T) {
	root := t.TempDir()
	j := func(p ...string) string { return filepath.Join(append([]string{root}, p...)...) }
	write(t, j("locked", "f.bin"), 10)
	write(t, j("gone", "inner", "f.bin"), 10)
	write(t, j("later", "f.bin"), 10)
	var mu sync.Mutex
	failing := map[string]error{j("locked"): fs.ErrPermission, j("gone", "inner"): fs.ErrPermission}
	list := func(path string, v *volInfo) ([]entry, error) {
		mu.Lock()
		err := failing[path]
		mu.Unlock()
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: path, Err: err}
		}
		return listDir(path, v)
	}
	s := scanDone(t, root, Options{Workers: 2, list: list})
	counts := func() (int64, int64, int) {
		p := s.Progress()
		return p.Errors, p.Denied, len(s.DeniedPaths(100))
	}
	if e, d, n := counts(); e != 2 || d != 2 || n != 2 {
		t.Fatalf("after the scan: %d errors, %d denied, %d paths; want 2, 2, 2", e, d, n)
	}
	mu.Lock()
	delete(failing, j("locked"))
	failing[j("later")] = fs.ErrPermission
	mu.Unlock()
	if err := os.RemoveAll(j("gone")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh([]Dirty{{Path: root, Subtree: true}}); err != nil {
		t.Fatal(err)
	}
	if e, d, n := counts(); e != 1 || d != 1 || n != 1 {
		t.Errorf("after the refresh: %d errors, %d denied, %d paths; want 1, 1, 1", e, d, n)
	}
	if got := s.DeniedPaths(10); len(got) != 1 || got[0] != j("later") {
		t.Errorf("denied paths %v, want %s", got, j("later"))
	}
}
