package dupes

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"diskvis/internal/scan"
)

const mib = 1 << 20

// data returns n pseudo-random bytes from seed.
func data(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, seed))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// scanned scans root and returns the tree.
func scanned(t *testing.T, root string) *scan.Tree {
	t.Helper()
	s, err := scan.Start(root, 1, scan.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	return s.Tree
}

// names returns each group as sorted base names, links in brackets.
func names(groups []Group) [][]string {
	out := make([][]string, 0, len(groups))
	for _, g := range groups {
		ns := make([]string, 0, len(g.Files))
		for _, m := range g.Files {
			var n strings.Builder
			n.WriteString(filepath.Base(m.File.Path))
			for _, l := range m.Links {
				n.WriteString("[" + filepath.Base(l.Path) + "]")
			}
			ns = append(ns, n.String())
		}
		sort.Strings(ns)
		out = append(out, ns)
	}
	return out
}

func TestFind(t *testing.T) {
	root := t.TempDir()
	big := data(1, 3*mib)
	write(t, filepath.Join(root, "a.bin"), big)
	write(t, filepath.Join(root, "sub", "b.bin"), big)
	write(t, filepath.Join(root, "sub", "deep", "c.bin"), big)
	// Same size and same three pieces, different elsewhere: only the full
	// hash tells it apart.
	near := slices.Clone(big)
	near[200_000] ^= 0xff
	write(t, filepath.Join(root, "near.bin"), near)
	// Same size, different start.
	other := slices.Clone(big)
	other[0] ^= 0xff
	write(t, filepath.Join(root, "other.bin"), other)
	// Small duplicates (read whole), and a lone file of a unique size.
	small := data(2, 100_000)
	write(t, filepath.Join(root, "s1"), small)
	write(t, filepath.Join(root, "s2"), small)
	write(t, filepath.Join(root, "lone"), data(3, 123_456))
	// Empty files are never duplicates.
	write(t, filepath.Join(root, "e1"), nil)
	write(t, filepath.Join(root, "e2"), nil)

	tree := scanned(t, root)
	files := tree.DupCandidates(tree.Root.ID, 1)
	for _, f := range files {
		if filepath.Base(f.Path) == "lone" || f.Size == 0 {
			t.Errorf("candidate %s should have been left out", f.Path)
		}
	}
	var last Progress
	res, err := Find(context.Background(), files, Options{Progress: func(p Progress) { last = p }})
	if err != nil {
		t.Fatal(err)
	}
	got := names(res.Groups)
	want := [][]string{{"a.bin", "b.bin", "c.bin"}, {"s1", "s2"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("groups = %v, want %v", got, want)
	}
	if !last.Done || last.Groups != 2 || last.Wasted != 2*3*mib+100_000 {
		t.Errorf("final progress = %+v", last)
	}
	// 5 large files: 3 pieces each; 3 of them alike after that, plus
	// near.bin, read in full; 2 small ones read whole.
	if wantBytes := int64(5*3*pieceSize + 4*3*mib + 2*100_000); last.BytesRead != wantBytes {
		t.Errorf("read %d bytes, want %d", last.BytesRead, wantBytes)
	}

	// The minimum size leaves the small ones out.
	res, err = Find(context.Background(), tree.DupCandidates(tree.Root.ID, mib), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Groups); len(got) != 1 || len(got[0]) != 3 {
		t.Errorf("with a 1 MiB minimum: %v", got)
	}
}

func TestHardLinks(t *testing.T) {
	root := t.TempDir()
	b := data(4, 2*mib)
	write(t, filepath.Join(root, "a"), b)
	write(t, filepath.Join(root, "copy"), b)
	if err := os.Link(filepath.Join(root, "a"), filepath.Join(root, "a-link")); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	// Links to one file and nothing else: no duplicates at all.
	write(t, filepath.Join(root, "x"), data(5, 2*mib+1))
	if err := os.Link(filepath.Join(root, "x"), filepath.Join(root, "x-link")); err != nil {
		t.Fatal(err)
	}

	tree := scanned(t, root)
	res, err := Find(context.Background(), tree.DupCandidates(tree.Root.ID, 1), Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Which link of a stands for the file depends on the listing order.
	got := names(res.Groups)
	want := [][]string{{"a[a-link]", "copy"}}
	alt := [][]string{{"a-link[a]", "copy"}}
	if !slices.EqualFunc(got, want, slices.Equal) && !slices.EqualFunc(got, alt, slices.Equal) {
		t.Fatalf("groups = %v, want %v", got, want)
	}
	if res.Links != 2 {
		t.Errorf("Links = %d, want 2", res.Links)
	}
}

func TestChangedSinceScan(t *testing.T) {
	root := t.TempDir()
	b := data(6, 2*mib)
	for _, n := range []string{"a", "b", "c"} {
		write(t, filepath.Join(root, n), b)
	}
	tree := scanned(t, root)
	// c is touched after the scan: same contents, but it is not what the
	// scan saw, so it is left out.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, "c"), later, later); err != nil {
		t.Fatal(err)
	}
	res, err := Find(context.Background(), tree.DupCandidates(tree.Root.ID, 1), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Groups); len(got) != 1 || !slices.Equal(got[0], []string{"a", "b"}) {
		t.Errorf("groups = %v", got)
	}
	if res.Changed != 1 {
		t.Errorf("Changed = %d, want 1", res.Changed)
	}

	// A file deleted since the scan cannot be read.
	if err := os.Remove(filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	res, err = Find(context.Background(), tree.DupCandidates(tree.Root.ID, 1), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 0 || res.Unreadable != 1 {
		t.Errorf("after deleting b: groups %v, unreadable %d", names(res.Groups), res.Unreadable)
	}
}

func TestChangedWhileReading(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "f")
	write(t, path, data(7, mib))
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st := &state{f: scan.DupFile{Path: path, Size: fi.Size(), MTime: fi.ModTime().Unix()}}
	o, err := open(st)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.file.Close() }()
	if err := o.unchanged(st); err != nil {
		t.Fatalf("unchanged before writing: %v", err)
	}
	// Another program appends while the file is being read.
	w, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString("more"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := o.unchanged(st); !errors.Is(err, errChanged) {
		t.Errorf("unchanged after appending = %v, want errChanged", err)
	}
	// And the next open sees the new size.
	if _, err := open(st); !errors.Is(err, errChanged) {
		t.Errorf("open after appending = %v, want errChanged", err)
	}
}

func TestCache(t *testing.T) {
	root := t.TempDir()
	b := data(8, 2*mib)
	write(t, filepath.Join(root, "a"), b)
	write(t, filepath.Join(root, "b"), b)
	tree := scanned(t, root)
	cache := NewCache()
	first, err := Find(context.Background(), tree.DupCandidates(tree.Root.ID, 1), Options{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	second, err := Find(context.Background(), tree.DupCandidates(tree.Root.ID, 1), Options{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	if first.Progress.BytesRead == 0 || second.Progress.BytesRead != 0 {
		t.Errorf("bytes read: first %d, second %d (want 0: cached)", first.Progress.BytesRead, second.Progress.BytesRead)
	}
	if len(second.Groups) != 1 || cache.Len() != 2 {
		t.Errorf("second run: %v, cache holds %d", names(second.Groups), cache.Len())
	}
}

func TestCancel(t *testing.T) {
	root := t.TempDir()
	b := data(9, 4*mib)
	for i := range 40 {
		write(t, filepath.Join(root, "d", string(rune('a'+i%26))+string(rune('a'+i/26))), b)
	}
	tree := scanned(t, root)
	files := tree.DupCandidates(tree.Root.ID, 1)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := Find(ctx, files, Options{})
	if !errors.Is(err, context.Canceled) || len(res.Groups) != 0 {
		t.Errorf("cancelled before starting: %v, %d groups", err, len(res.Groups))
	}

	// Cancelled at the first progress report: returns promptly.
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	start := time.Now()
	res, err = Find(ctx, files, Options{Interval: time.Millisecond, Progress: func(Progress) { cancel() }})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if !res.Progress.Done {
		t.Error("final progress not marked done")
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %v to stop", d)
	}
}

// Full reads pushed to the front go first, the last pushed first, without
// moving the queued reads (pushing to the front cost O(n) per push).
func TestQueueOrder(t *testing.T) {
	q := newQueue(false)
	mk := func(size int64) job { return job{st: &state{f: scan.DupFile{Size: size}}} }
	for i := range int64(3) {
		q.push(mk(i+1), false)
	}
	q.push(mk(10), true)
	q.push(mk(20), true)
	got := make([]int64, 0, 5)
	for range 5 {
		j, ok := q.pop()
		if !ok {
			t.Fatal("closed")
		}
		got = append(got, j.st.f.Size)
	}
	if want := []int64{20, 10, 1, 2, 3}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
	// Many front pushes onto a long queue stay cheap.
	for i := range int64(100_000) {
		q.push(mk(i), false)
	}
	start := time.Now()
	for i := range int64(100_000) {
		q.push(mk(i), true)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("100,000 front pushes took %v", d)
	}
	q.close()
}
