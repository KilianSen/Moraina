package snapshot

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"diskvis/internal/configdir"
	"diskvis/internal/scan"
)

// craft writes a snapshot of the given records as they are, without the
// checks a tree would make, so tests can build files a crafted snapshot
// could hold. Records come from gen, n of them.
func craft(t *testing.T, meta Meta, level, n int, gen func(i int, rec *scan.Record)) []byte {
	t.Helper()
	head, err := json.Marshal(meta)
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
	zw, err := gzip.NewWriterLevel(&out, level)
	if err != nil {
		t.Fatal(err)
	}
	bw := bufio.NewWriterSize(zw, 64<<10)
	e := encoder{w: bw}
	var rec scan.Record
	for i := range n {
		gen(i, &rec)
		if err := e.record(&rec); err != nil {
			t.Fatal(err)
		}
	}
	e.uvarint(e.count)
	e.bytes(trailerMark)
	if err := bw.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// flat returns a generator of a root folder with the given child names.
func flat(names ...string) (int, func(int, *scan.Record)) {
	return len(names) + 1, func(i int, rec *scan.Record) {
		if i == 0 {
			*rec = scan.Record{Flags: scan.RecDir | scan.RecListed, Children: len(names)}
			return
		}
		*rec = scan.Record{Name: names[i-1], Size: 1, Alloc: 1}
	}
}

// Names that would make a path leave the scanned folder are refused.
func TestCraftedNames(t *testing.T) {
	for _, tc := range []struct {
		os, name string
		bad      bool
	}{
		{"windows", `..`, true},
		{"windows", `.`, true},
		{"windows", `..\..\Documents`, true},
		{"windows", `cache.tmp\..\..\AppData\evil.exe`, true},
		{"windows", `a/b`, true},
		{"windows", `C:evil`, true},
		{"linux", `../etc`, true},
		{"linux", `..`, true},
		{"linux", `back\slash`, false}, // a valid Linux name
		{"windows", `ok name.txt`, false},
	} {
		root := `C:\scan`
		if tc.os != "windows" {
			root = "/scan"
		}
		n, gen := flat(tc.name)
		data := craft(t, Meta{RootPath: root, OS: tc.os, Files: 1}, gzip.BestSpeed, n, gen)
		_, _, err := Load(bytes.NewReader(data))
		if tc.bad && !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s name %q: %v, want ErrCorrupt", tc.os, tc.name, err)
		}
		if !tc.bad && err != nil {
			t.Errorf("%s name %q: %v", tc.os, tc.name, err)
		}
	}
	// The root must be absolute.
	for _, root := range []string{`scan`, `..\x`, `C:relative`} {
		n, gen := flat("a")
		if _, _, err := Load(bytes.NewReader(craft(t, Meta{RootPath: root, OS: "windows", Files: 1}, 1, n, gen))); !errors.Is(err, ErrCorrupt) {
			t.Errorf("root %q: %v, want ErrCorrupt", root, err)
		}
	}
}

// Whatever a snapshot made elsewhere holds, LocalPath never leaves the root
// here: a Linux name with a backslash is not a path on Windows.
func TestLocalPathForeignNames(t *testing.T) {
	root := `C:\scan`
	if runtime.GOOS != "windows" {
		root = "/scan"
	}
	n, gen := flat(`x\..\..\evil`, "fine")
	tr, _, err := Load(bytes.NewReader(craft(t, Meta{RootPath: root, OS: "linux", Files: 2}, 1, n, gen)))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint32{1, 2} {
		it, _ := tr.Node(id)
		p, err := tr.LocalPath(id)
		bad := strings.Contains(it.Name, `\`) && runtime.GOOS == "windows"
		switch {
		case bad && !errors.Is(err, scan.ErrUnsafePath):
			t.Errorf("%q: LocalPath = %q, %v; want ErrUnsafePath", it.Name, p, err)
		case !bad && (err != nil || !strings.HasPrefix(p, root)):
			t.Errorf("%q: LocalPath = %q, %v", it.Name, p, err)
		}
	}
}

func TestImportJSONTraversal(t *testing.T) {
	for _, doc := range []string{
		`{"root":"C:\\scan","tree":{"name":"C:\\scan","type":"dir","children":[{"name":"..\\..\\x","type":"file","size":1}]}}`,
		`{"root":"/scan","tree":{"name":"/scan","type":"dir","children":[{"name":"..","type":"file","size":1}]}}`,
		`{"root":"relative","tree":{"name":"relative","type":"dir","children":[{"name":"a","type":"file","size":1}]}}`,
	} {
		if _, _, err := ImportJSON(strings.NewReader(doc)); err == nil {
			t.Errorf("imported %s", doc)
		}
	}
}

// A small file that expands to a huge one is refused early, without
// building the tree it describes.
func TestDecompressionBomb(t *testing.T) {
	const n = 20_000_000 // 6 bytes each: 120 MB of records
	gen := func(i int, rec *scan.Record) {
		if i == 0 {
			*rec = scan.Record{Flags: scan.RecDir | scan.RecListed, Children: n - 1}
			return
		}
		*rec = scan.Record{Name: "a", Size: 1, Alloc: 1}
	}
	// The metadata claims as many files, so only the ratio stops it.
	data := craft(t, Meta{RootPath: `C:\bomb`, OS: "windows", Files: n}, gzip.BestCompression, n, gen)
	t.Logf("%d bytes for %d records", len(data), n)
	var stats runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&stats)
	before := stats.TotalAlloc
	_, _, err := Load(bytes.NewReader(data))
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("bomb: %v, want ErrCorrupt", err)
	}
	runtime.ReadMemStats(&stats)
	grew := stats.TotalAlloc - before
	t.Logf("refused after allocating %d MiB", grew>>20)
	if grew > 150<<20 {
		t.Errorf("loading the bomb allocated %d MiB", grew>>20)
	}
	sn, sgen := flat("a")
	small, _, err := Load(bytes.NewReader(craft(t, Meta{RootPath: `C:\bomb`, OS: "windows", Files: 1}, 1, sn, sgen)))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Compare(small, bytes.NewReader(data), true); !errors.Is(err, ErrCorrupt) {
		t.Errorf("compare with the bomb: %v", err)
	}
}

// More records than the metadata counts are refused as soon as they pass
// the limit.
func TestRecordLimit(t *testing.T) {
	const n = 200_000
	gen := func(i int, rec *scan.Record) {
		if i == 0 {
			*rec = scan.Record{Flags: scan.RecDir | scan.RecListed, Children: n - 1}
			return
		}
		*rec = scan.Record{Name: "f" + strings.Repeat("x", i%7), Size: int64(i), Alloc: int64(i)}
	}
	data := craft(t, Meta{RootPath: `C:\many`, OS: "windows", Files: 10}, gzip.BestSpeed, n, gen)
	if _, _, err := Load(bytes.NewReader(data)); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "more records") {
		t.Errorf("records beyond the metadata: %v", err)
	}
	ok := craft(t, Meta{RootPath: `C:\many`, OS: "windows", Files: n - 1, Dirs: 0}, gzip.BestSpeed, n, gen)
	if _, _, err := Load(bytes.NewReader(ok)); err != nil {
		t.Errorf("records the metadata counts: %v", err)
	}
}

func TestInstallID(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(configdir.EnvOverride, dir)
	id := InstallID()
	if len(id) != 32 {
		t.Fatalf("InstallID = %q", id)
	}
	if again := InstallID(); again != id {
		t.Errorf("InstallID changed: %q then %q", id, again)
	}
	if err := os.WriteFile(dir+"/install-id", []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := InstallID(); len(got) != 32 || got == id {
		t.Errorf("a broken ID file gave %q", got)
	}
}
