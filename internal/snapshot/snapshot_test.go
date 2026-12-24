package snapshot

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"moraina/internal/patterns"
	"moraina/internal/scan"
)

func write(t testing.TB, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

// scanDir scans a temporary tree to the end.
func scanDir(t testing.TB, root string) *scan.Scan {
	t.Helper()
	sc, err := scan.Start(root, 1, scan.Options{Workers: 4})
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	return sc
}

func sampleTree(t testing.TB) string {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "a", "big.bin"), 50_000)
	write(t, filepath.Join(root, "a", "deep", "x", "y", "z.txt"), 1_000)
	write(t, filepath.Join(root, "b", "one.txt"), 2_000)
	write(t, filepath.Join(root, "b", "Two.TXT"), 3_000)
	write(t, filepath.Join(root, "proj", "node_modules", "lib", "index.js"), 700)
	write(t, filepath.Join(root, "proj", "package.json"), 10)
	write(t, filepath.Join(root, "top.log"), 500)
	write(t, filepath.Join(root, "ünïcode ✓", "名前.txt"), 42)
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

// dump lists every node below id with all it shows, by path.
func dump(tr *scan.Tree, id uint32, prefix string, out map[string]string) {
	kids := tr.SortedChildren(id, scan.ModeSize)
	for i := range kids {
		it := &kids[i]
		p := prefix + "/" + it.Name
		out[p] = fmt.Sprintf("dir=%v size=%d alloc=%d files=%d dirs=%d mtime=%d err=%v link=%v mount=%v cloud=%v "+
			"hidden=%v excluded=%v followed=%v tag=%d kids=%v",
			it.IsDir, it.Size, it.Alloc, it.Files, it.Dirs, it.MTime, it.Error, it.Link, it.Mount, it.Cloud,
			it.Hidden, it.Excluded, it.Followed, it.Tag, it.HasChildren)
		dump(tr, it.ID, p, out)
	}
}

func TestRoundTrip(t *testing.T) {
	sc := scanDir(t, sampleTree(t))
	meta := MetaFor(sc, "test")
	var buf bytes.Buffer
	if err := Write(context.Background(), &buf, sc.Tree, meta); err != nil {
		t.Fatal(err)
	}
	tr, got, err := Load(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if got.RootPath != sc.Tree.RootPath || got.Files != meta.Files || got.Bytes != meta.Bytes || got.Host != meta.Host || got.TakenAt != meta.TakenAt {
		t.Fatalf("meta = %+v, want %+v", got, meta)
	}
	a, b := map[string]string{}, map[string]string{}
	dump(sc.Tree, sc.Tree.Root.ID, "", a)
	dump(tr, tr.Root.ID, "", b)
	if len(a) != len(b) {
		t.Fatalf("%d nodes, want %d", len(b), len(a))
	}
	for p, want := range a {
		if b[p] != want {
			t.Errorf("%s: %s\nwant %s", p, b[p], want)
		}
	}
	wantRoot, _ := sc.Tree.Node(sc.Tree.Root.ID)
	gotRoot, _ := tr.Node(tr.Root.ID)
	if gotRoot.Size != wantRoot.Size || gotRoot.Alloc != wantRoot.Alloc || gotRoot.Files != wantRoot.Files || gotRoot.Dirs != wantRoot.Dirs {
		t.Fatalf("root = %+v, want %+v", gotRoot, wantRoot)
	}
	// The cleanup view works on the loaded tree: node_modules is tagged.
	if g := tr.Cleanup(tr.Root.ID, scan.ModeSize, sc.StartedAt()); len(g) == 0 {
		t.Error("no cleanup groups in the loaded tree")
	}

	// As a scan, it reports the saved totals.
	ls := scan.Loaded(tr, 7, got.Progress(), got.DeniedPaths, &scan.Origin{Host: got.Host})
	p := ls.Progress()
	if !p.Done || p.Files != meta.Files || p.Bytes != meta.Bytes || p.Generation != 7 || p.Snapshot == nil {
		t.Fatalf("loaded progress = %+v", p)
	}
	ls.Cancel() // harmless
	if err := ls.Remove(tr.Root.ID); !errors.Is(err, scan.ErrRemoveRoot) {
		t.Fatalf("remove root: %v", err)
	}
}

func TestWriteFileAndMeta(t *testing.T) {
	sc := scanDir(t, sampleTree(t))
	path := filepath.Join(t.TempDir(), "s"+Ext)
	if err := WriteFile(context.Background(), path, sc.Tree, MetaFor(sc, "test")); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMeta(path)
	if err != nil || m.RootPath != sc.Tree.RootPath {
		t.Fatalf("ReadMeta = %+v, %v", m, err)
	}
	if _, _, err := LoadFile(path); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("%d files in the folder, want only the snapshot", len(entries))
	}
}

func snapshotBytes(t testing.TB) []byte {
	t.Helper()
	sc := scanDir(t, sampleTree(t))
	var buf bytes.Buffer
	if err := Write(context.Background(), &buf, sc.Tree, MetaFor(sc, "test")); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCorrupt(t *testing.T) {
	data := snapshotBytes(t)
	// Every truncation fails cleanly.
	for n := range data {
		if _, _, err := Load(bytes.NewReader(data[:n])); err == nil {
			t.Fatalf("truncated to %d of %d bytes: no error", n, len(data))
		}
	}
	// Trailing data is refused.
	if _, _, err := Load(bytes.NewReader(append(bytes.Clone(data), 0))); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("trailing byte: %v", err)
	}
	// Flipped bytes never panic; in the body, the checksum catches them.
	for i := range data {
		bad := bytes.Clone(data)
		bad[i] ^= 0x5a
		_, _, _ = Load(bytes.NewReader(bad))
	}
	if _, _, err := Load(bytes.NewReader([]byte("PK\x03\x04 not a snapshot at all"))); !errors.Is(err, ErrNotSnapshot) {
		t.Fatalf("zip file: %v", err)
	}
	future := bytes.Clone(data)
	future[8] = 9
	if _, _, err := Load(bytes.NewReader(future)); err == nil {
		t.Fatal("format 9 accepted")
	}
	// A newer minor version is read.
	newer := bytes.Clone(data)
	newer[10] = 7
	if _, _, err := Load(bytes.NewReader(newer)); err != nil {
		t.Fatalf("minor version 7: %v", err)
	}
}

func FuzzLoad(f *testing.F) {
	data := snapshotBytes(f)
	f.Add(data)
	f.Add(data[:len(data)/2])
	f.Add([]byte(magic))
	f.Fuzz(func(_ *testing.T, b []byte) {
		tr, _, err := Load(bytes.NewReader(b))
		if err == nil {
			// Whatever loaded must be queryable.
			tr.Rows(map[uint32]bool{tr.Root.ID: true}, scan.ModeSize, 100)
		}
	})
}

func TestCompareFile(t *testing.T) {
	root := sampleTree(t)
	sc := scanDir(t, root)
	path := filepath.Join(t.TempDir(), "old"+Ext)
	if err := WriteFile(context.Background(), path, sc.Tree, MetaFor(sc, "test")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "a", "new.bin"), 9_000)
	if err := os.Remove(filepath.Join(root, "top.log")); err != nil {
		t.Fatal(err)
	}
	sc2 := scanDir(t, root)
	d, _, err := CompareFile(sc2.Tree, path, FoldCase("windows"))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := d.Change(sc2.Tree.Root.ID)
	if c.Size != 9_000-500 || c.Files != 0 {
		t.Fatalf("root change = %+v, want size 8500, files 0", c)
	}
	grew := d.GrewMost(sc2.Tree.Root.ID, 5, scan.ModeSize)
	if len(grew) == 0 || grew[0].Name != "new.bin" || !grew[0].Change.New {
		t.Fatalf("grew most = %+v", grew)
	}
}

// FuzzBody fuzzes the records themselves, behind a valid header and gzip
// stream (FuzzLoad rarely gets past the checksum).
func FuzzBody(f *testing.F) {
	data := snapshotBytes(f)
	rd, err := NewReader(bytes.NewReader(data))
	if err != nil {
		f.Fatal(err)
	}
	body, err := io.ReadAll(rd.zr)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(body)
	f.Add([]byte{1, 0, 0, 2, 0, 0, 0, 0, 0, 0})
	f.Fuzz(func(_ *testing.T, b []byte) {
		var buf bytes.Buffer
		head, _ := json.Marshal(Meta{RootPath: "/r"})
		var fixed [16]byte
		copy(fixed[:], magic)
		binary.LittleEndian.PutUint16(fixed[8:], major)
		binary.LittleEndian.PutUint32(fixed[12:], uint32(len(head)))
		buf.Write(fixed[:])
		buf.Write(head)
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(b)
		_ = zw.Close()
		tr, _, err := Load(bytes.NewReader(buf.Bytes()))
		if err == nil {
			tr.Rows(map[uint32]bool{tr.Root.ID: true}, scan.ModeSize, 100)
			tr.Treemap(tr.Root.ID, scan.ModeSize)
		}
		// The same records as a baseline of a comparison.
		base := buf.Bytes()
		if tr != nil {
			_, _, _ = Compare(tr, bytes.NewReader(base), true)
		}
	})
}

// buildTree builds a tree from records, as a snapshot reader would.
func buildTree(t *testing.T, root string, recs []scan.Record) *scan.Tree {
	t.Helper()
	i := 0
	tr, err := scan.Build(root, func(rec *scan.Record) error {
		*rec = recs[i]
		i++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestRoundTripSettingsFlags(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	ruleID := patterns.Default().Rules()[0].ID
	recs := []scan.Record{
		{Flags: scan.RecDir | scan.RecListed, Children: 4},
		{Name: ".cache", Flags: scan.RecDir | scan.RecListed | scan.RecHidden, Children: 1},
		{Name: "h.bin", Flags: scan.RecHidden, Size: 100, Alloc: 4096},
		{Name: "excluded", Flags: scan.RecDir | scan.RecExcluded},
		{Name: "followed", Flags: scan.RecDir | scan.RecListed | scan.RecFollowed, Children: 1},
		{Name: "f.bin", Size: 200, Alloc: 4096},
		{Name: "tagged", Flags: scan.RecDir | scan.RecListed, Tag: 1},
	}
	tr := buildTree(t, root, recs)
	sc := scan.Loaded(tr, 1, scan.Progress{RootPath: root, Done: true}, nil, nil)
	meta := MetaFor(sc, "test")
	if len(meta.Rules) == 0 || meta.Rules[0] != ruleID {
		t.Fatalf("meta rules %v", meta.Rules)
	}
	var buf bytes.Buffer
	if err := Write(context.Background(), &buf, tr, meta); err != nil {
		t.Fatal(err)
	}
	back, got, err := Load(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	a, b := map[string]string{}, map[string]string{}
	dump(tr, tr.Root.ID, "", a)
	dump(back, back.Root.ID, "", b)
	for p, want := range a {
		if b[p] != want {
			t.Errorf("%s: %s\nwant %s", p, b[p], want)
		}
	}
	for p, want := range map[string]string{"/.cache": "hidden=true", "/excluded": "excluded=true", "/followed": "followed=true"} {
		if !bytes.Contains([]byte(b[p]), []byte(want)) {
			t.Errorf("%s: %s, want %s", p, b[p], want)
		}
	}
	// The excluded folder counts nothing: three folders below the root
	// (.cache, followed, tagged) and two files.
	rootItem, _ := back.Node(back.Root.ID)
	if rootItem.Dirs != 3 || rootItem.Files != 2 || rootItem.Size != 300 {
		t.Errorf("root %+v", rootItem)
	}
	// Hiding hidden items leaves .cache out of the rows.
	back.SetShowHidden(false)
	for _, r := range back.Rows(map[uint32]bool{back.Root.ID: true}, scan.ModeSize, 100) {
		if r.Name == ".cache" {
			t.Error(".cache listed with hidden items hidden")
		}
	}

	// Tags follow the rules by ID: with the rule disabled, nothing is tagged.
	set := patterns.CompileSet(nil, []string{ruleID}, patterns.HostEnv())
	back.Retag(set.Matcher, got.Rules)
	for p, line := range dumpTree(back) {
		if !bytes.Contains([]byte(line), []byte("tag=0")) {
			t.Errorf("%s still tagged: %s", p, line)
		}
	}

	// A 1.0 file (the minor version patched back) reads the same.
	old := bytes.Clone(buf.Bytes())
	binary.LittleEndian.PutUint16(old[10:], 0)
	if _, _, err := Load(bytes.NewReader(old)); err != nil {
		t.Fatalf("1.0 file: %v", err)
	}
}

func dumpTree(tr *scan.Tree) map[string]string {
	out := map[string]string{}
	dump(tr, tr.Root.ID, "", out)
	return out
}
