package dupes

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"moraina/internal/drive"
	"moraina/internal/scan"
)

// TestCachePersisted checks that hashes survive a restart (a new cache on
// the same file reads nothing), and that a file rewritten with its size
// and modification time put back is read again: its change time differs.
func TestCachePersisted(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(t.TempDir(), "cache.bin")
	b := data(21, 2*mib)
	write(t, filepath.Join(root, "a"), b)
	write(t, filepath.Join(root, "b"), b)
	tree := scanned(t, root)
	files := tree.DupCandidates(tree.Root.ID, 1)

	c := OpenCache(file)
	first, err := Find(context.Background(), files, Options{Cache: c})
	if err != nil || len(first.Groups) != 1 || first.Progress.BytesRead == 0 {
		t.Fatalf("first run: %v, %v, read %d", err, names(first.Groups), first.Progress.BytesRead)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	c = OpenCache(file)
	second, err := Find(context.Background(), files, Options{Cache: c})
	if err != nil || len(second.Groups) != 1 || second.Progress.BytesRead != 0 {
		t.Fatalf("after a restart: %v, %v, read %d (want 0: cached)", err, names(second.Groups), second.Progress.BytesRead)
	}

	// b gets other contents of the same size, and its old times back.
	st, err := os.Stat(filepath.Join(root, "b"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // a change time the clock can tell apart
	write(t, filepath.Join(root, "b"), data(22, 2*mib))
	if err := os.Chtimes(filepath.Join(root, "b"), st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	c = OpenCache(file)
	third, err := Find(context.Background(), files, Options{Cache: c})
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Groups) != 0 || third.Progress.BytesRead == 0 {
		t.Fatalf("rewritten with its times put back: %v, read %d (want no group, b read again)", names(third.Groups), third.Progress.BytesRead)
	}
}

func TestCacheFileDamaged(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cache.bin")
	c := OpenCache(file)
	k := cacheKey{id: identity{vol: 1, ino: [2]uint64{2, 0}, ok: true}, size: 10, mtimeNs: 3, ctimeNs: 4}
	c.put(k, entry{partial: sha256.Sum256([]byte("x")), hasFull: true, full: sha256.Sum256([]byte("x"))})
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if n := OpenCache(file).Len(); n != 1 {
		t.Fatalf("reopened cache holds %d, want 1", n)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{
		append(slices.Clone(data[:20]), 1),                                     // cut short
		func() []byte { d := slices.Clone(data); d[30] ^= 1; return d }(),      // a hash changed
		func() []byte { d := slices.Clone(data); copy(d, "MDH0"); return d }(), // another version
		{},
	} {
		if err := os.WriteFile(file, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if n := OpenCache(file).Len(); n != 0 {
			t.Errorf("damaged file (%d bytes) gave %d entries", len(bad), n)
		}
	}
	// Nothing at all there: an empty cache.
	if n := OpenCache(filepath.Join(t.TempDir(), "missing")).Len(); n != 0 {
		t.Errorf("missing file gave %d entries", n)
	}
}

// TestCacheSaveLimits checks what Save keeps: entries by identity only,
// none unused for maxSavedAge, the most recently used first, and what
// another instance saved to the file meanwhile.
func TestCacheSaveLimits(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cache.bin")
	now := time.Unix(1_800_000_000, 0)
	c := OpenCache(file)
	c.now = func() time.Time { return now }
	key := func(ino uint64) cacheKey {
		return cacheKey{id: identity{vol: 7, ino: [2]uint64{ino, 0}, ok: true}, size: int64(ino), mtimeNs: 1, ctimeNs: 2}
	}
	c.put(key(1), entry{})
	c.put(cacheKey{path: `C:\share\f`, size: 5}, entry{}) // no identity: session only
	c.mu.Lock()
	old := key(2)
	c.entries[old] = entry{used: now.Add(-maxSavedAge - time.Hour).Unix()}
	c.mu.Unlock()
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	// Another instance saves its own entry; nothing is lost.
	other := OpenCache(file)
	other.now = func() time.Time { return now }
	other.put(key(3), entry{})
	if err := other.Save(); err != nil {
		t.Fatal(err)
	}
	got := readCacheFile(file, now)
	if len(got) != 2 {
		t.Fatalf("saved %d entries, want 2: %v", len(got), got)
	}
	for _, k := range []cacheKey{key(1), key(3)} {
		if _, ok := got[k]; !ok {
			t.Errorf("entry %v not saved", k)
		}
	}
	// Unchanged since: Save writes nothing.
	st, _ := os.Stat(file)
	if err := other.Save(); err != nil {
		t.Fatal(err)
	}
	if st2, _ := os.Stat(file); !st2.ModTime().Equal(st.ModTime()) {
		t.Error("an unchanged cache was written again")
	}

	// The file keeps the most recently used maxSavedEntries.
	recs := make([]record, 0, maxSavedEntries+10)
	for i := range maxSavedEntries + 10 {
		recs = append(recs, record{key(uint64(i + 10)), entry{used: now.Unix() - int64(i)}})
	}
	var buf bytes.Buffer
	if err := writeCache(&buf, recs[:maxSavedEntries]); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	more := OpenCache(file)
	more.now = func() time.Time { return now.Add(time.Second) }
	more.put(key(5), entry{})
	if err := more.Save(); err != nil {
		t.Fatal(err)
	}
	got = readCacheFile(file, now)
	if _, ok := got[key(5)]; len(got) != maxSavedEntries || !ok {
		t.Errorf("saved %d entries (newest kept: %v), want %d", len(got), ok, maxSavedEntries)
	}
	if _, ok := got[recs[maxSavedEntries-1].k]; ok {
		t.Error("the least recently used entry was kept over the limit")
	}
}

func TestCacheEvict(t *testing.T) {
	c := NewCache()
	for i := range 10 {
		c.entries[cacheKey{size: int64(i)}] = entry{used: int64(i)}
	}
	c.evict(4)
	if len(c.entries) != 4 {
		t.Fatalf("kept %d, want 4", len(c.entries))
	}
	for k := range c.entries {
		if k.size < 6 {
			t.Errorf("kept %d, an older entry", k.size)
		}
	}
}

func TestChangeTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	write(t, path, []byte("x"))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	info, err := statFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(time.Unix(0, info.ctimeNs)); info.ctimeNs == 0 || d < -time.Hour || d > time.Hour {
		t.Errorf("change time %v, want about now", time.Unix(0, info.ctimeNs))
	}
}

// TestReaders checks the readers per volume by what it is on, and that a
// hard disk's files are read in path order.
func TestReaders(t *testing.T) {
	orig := mediaOf
	t.Cleanup(func() { mediaOf = orig })
	mk := func(path string) job { return job{st: &state{f: scan.DupFile{Path: path}}} }
	for kind, want := range map[drive.Kind]int{drive.KindSSD: ssdReaders, drive.KindHDD: hddReaders, drive.KindUnknown: localReaders} {
		mediaOf = func(string) drive.Kind { return kind }
		q := newQueue(false)
		for _, p := range []string{"/d/b", "/a/z", "/d/a"} {
			q.push(mk(p), false)
		}
		if got := readersFor(q); got != want {
			t.Errorf("%s: %d readers, want %d", kind, got, want)
		}
		if kind == drive.KindHDD {
			got := make([]string, 0, len(q.jobs))
			for _, j := range q.jobs {
				got = append(got, j.st.f.Path)
			}
			if want := []string{"/a/z", "/d/a", "/d/b"}; !slices.Equal(got, want) {
				t.Errorf("hard disk order %v, want %v", got, want)
			}
		}
	}
	mediaOf = func(string) drive.Kind { t.Error("a network drive's media was asked for"); return drive.KindSSD }
	if got := readersFor(newQueue(true)); got != networkReaders {
		t.Errorf("network: %d readers, want %d", got, networkReaders)
	}
}
