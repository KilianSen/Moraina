package snapshot

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"diskvis/internal/scan"
)

// linkedRecords: a file, a further hard link of it (allocating nothing)
// and, crafted, a folder marked linked, which a reader must ignore.
var linkedRecords = []scan.Record{
	{Flags: scan.RecDir | scan.RecListed, Children: 3},
	{Name: "a.bin", Size: 1 << 20, Alloc: 1 << 20},
	{Name: "b.bin", Flags: scan.RecLinked, Size: 1 << 20},
	{Name: "d", Flags: scan.RecDir | scan.RecListed | scan.RecLinked, Children: 1},
	{Name: "c.bin", Size: 10, Alloc: 4096},
}

// exportFlags returns each node's record flags by name, as Export writes them.
func exportFlags(t *testing.T, tr *scan.Tree) map[string]uint32 {
	t.Helper()
	out := map[string]uint32{}
	err := tr.Export(context.Background(), func(rec *scan.Record) error {
		out[rec.Name] = rec.Flags
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A further hard link keeps its flag through a snapshot, so that a loaded
// scan's insights and hard-link handling match the live scan's; on a
// folder the flag is dropped.
func TestRoundTripLinked(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	tr := buildTree(t, root, linkedRecords)
	before := exportFlags(t, tr)
	if before["b.bin"]&scan.RecLinked == 0 || before["d"]&scan.RecLinked != 0 {
		t.Fatalf("built tree flags %v", before)
	}
	sc := scan.Loaded(tr, 1, scan.Progress{RootPath: root, Done: true}, nil, nil)
	var buf bytes.Buffer
	if err := Write(context.Background(), &buf, tr, MetaFor(sc, "test")); err != nil {
		t.Fatal(err)
	}
	if v := binary.LittleEndian.Uint16(buf.Bytes()[10:]); v != minor || minor < 2 {
		t.Fatalf("minor version %d", v)
	}
	back, _, err := Load(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	got := exportFlags(t, back)
	for name, want := range before {
		if got[name] != want {
			t.Errorf("%s: flags %#x, want %#x", name, got[name], want)
		}
	}
	if out := os.Getenv("DISKVIS_LINKED_FIXTURE_OUT"); out != "" {
		// For checking by hand that an older version reads it.
		if err := os.WriteFile(out, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// A file written before 1.2 (testdata/v1.1.diskvis, written by DiskVis
// with format 1.1) loads as before: nothing is linked.
func TestLoadV11Fixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "v1.1.diskvis"))
	if err != nil {
		t.Fatal(err)
	}
	if v := binary.LittleEndian.Uint16(data[10:]); v != 1 {
		t.Fatalf("fixture minor version %d", v)
	}
	tr, meta, err := Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if meta.RootPath != "/fixture" || meta.Files != 3 || meta.Dirs != 2 {
		t.Errorf("meta %+v", meta)
	}
	want := map[string]string{
		"/a.bin":       "dir=false size=1048576 alloc=1048576 files=0 dirs=0 mtime=1700000000 err=false link=false mount=false cloud=false hidden=false excluded=false followed=false tag=0 kids=false",
		"/b.bin":       "dir=false size=1048576 alloc=0 files=0 dirs=0 mtime=1700000100 err=false link=false mount=false cloud=false hidden=false excluded=false followed=false tag=0 kids=false",
		"/.cache":      "dir=true size=10 alloc=4096 files=1 dirs=0 mtime=1700000200 err=false link=false mount=false cloud=false hidden=true excluded=false followed=false tag=0 kids=true",
		"/.cache/c.ld": "dir=false size=10 alloc=4096 files=0 dirs=0 mtime=1700000300 err=false link=false mount=false cloud=false hidden=false excluded=false followed=false tag=0 kids=false",
		"/x":           "dir=true size=0 alloc=0 files=0 dirs=0 mtime=1700000400 err=false link=false mount=false cloud=false hidden=false excluded=true followed=false tag=0 kids=false",
	}
	got := dumpTree(tr)
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s:\n got %s\nwant %s", p, got[p], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d nodes, want %d: %v", len(got), len(want), got)
	}
	for name, f := range exportFlags(t, tr) {
		if f&scan.RecLinked != 0 {
			t.Errorf("%s linked in a 1.1 file", name)
		}
	}
}

// Bits a reader does not know are ignored, as a 1.1 reader ignores the
// linked bit (11) of a 1.2 file: a record with bit 12 set loads.
func TestUnknownRecordBitIgnored(t *testing.T) {
	head, err := json.Marshal(Meta{RootPath: "/r", OS: "linux", Files: 1, Bytes: 5, Alloc: 4096})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	var fixed [16]byte
	copy(fixed[:], magic)
	binary.LittleEndian.PutUint16(fixed[8:], major)
	binary.LittleEndian.PutUint16(fixed[10:], minor)
	binary.LittleEndian.PutUint32(fixed[12:], uint32(len(head)))
	out.Write(fixed[:])
	out.Write(head)
	zw := gzip.NewWriter(&out)
	bw := bufio.NewWriter(zw)
	e := encoder{w: bw}
	// The root: a listed folder with one child.
	e.uvarint(uint64(scan.RecDir | scan.RecListed))
	e.uvarint(0) // name
	e.varint(0)  // mtime
	e.uvarint(1) // children
	// A file with an unknown bit.
	e.uvarint(1 << 12)
	e.uvarint(1)
	e.bytes("f")
	e.varint(0)
	e.uvarint(5)       // size
	e.varint(4096 - 5) // alloc - size
	e.uvarint(2)       // records
	e.bytes(trailerMark)
	if err := bw.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	back, _, err := Load(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if it, ok := back.Node(back.Root.ID); !ok || it.Files != 1 || it.Size != 5 || it.Alloc != 4096 {
		t.Errorf("root %+v", it)
	}
}
