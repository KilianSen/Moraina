package snapshot

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/scan"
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

func TestSecret(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(configdir.EnvOverride, dir)
	key := secret()
	if len(key) != 2*sealKeySize {
		t.Fatalf("secret = %q", key)
	}
	if again := secret(); again != key {
		t.Errorf("secret changed: %q then %q", key, again)
	}
	if err := os.WriteFile(filepath.Join(dir, sealKeyFile), []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := secret(); len(got) != 2*sealKeySize || got == key {
		t.Errorf("a broken key file gave %q", got)
	}
	// The old installation ID is only read, never made.
	if id := LegacyInstallID(); id != "" {
		t.Errorf("LegacyInstallID = %q without a file", id)
	}
	if _, err := os.Stat(filepath.Join(dir, installIDFile)); err == nil {
		t.Error("LegacyInstallID created the file")
	}
	const old = "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(dir, installIDFile), []byte(old+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if id := LegacyInstallID(); id != old {
		t.Errorf("LegacyInstallID = %q", id)
	}
}

// A second instance starting while the first has created the key file but
// not written it yet takes the first one's key.
func TestSecretFirstRun(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(configdir.EnvOverride, dir)
	path := filepath.Join(dir, sealKeyFile)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	first := strings.Repeat("0123456789abcdef", 4)
	// The first instance writes its secret while this one waits for it,
	// after the first try found the file empty.
	sleeps := 0
	var werr error
	saved := secretSleep
	secretSleep = func(time.Duration) {
		sleeps++
		if sleeps == 2 {
			werr = os.WriteFile(path, []byte(first+"\n"), 0o600)
		}
	}
	t.Cleanup(func() { secretSleep = saved })
	got := secret()
	if werr != nil {
		t.Fatal(werr)
	}
	if sleeps < 2 {
		t.Fatalf("secret did not wait for the file (%d waits)", sleeps)
	}
	if got != first {
		t.Errorf("secret = %q, want the first instance's %q", got, first)
	}
}

// Metadata padded to its limit does not raise the bomb guard's limits:
// they count the compressed records, not the header.
func TestBombGuardPaddedHeader(t *testing.T) {
	const n = 1_500_000
	gen := func(i int, rec *scan.Record) {
		if i == 0 {
			*rec = scan.Record{Flags: scan.RecDir | scan.RecListed, Children: n - 1}
			return
		}
		*rec = scan.Record{Name: "a", Size: 1, Alloc: 1}
	}
	pad := make([]string, 0, 64)
	for range 60 {
		pad = append(pad, strings.Repeat("p", 16<<10))
	}
	meta := Meta{RootPath: `C:\bomb`, OS: "windows", Files: n, DeniedPaths: pad}
	data := craft(t, meta, gzip.BestCompression, n, gen)
	t.Logf("%d bytes for %d records", len(data), n)
	if _, _, err := Load(bytes.NewReader(data)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("bomb behind padded metadata: %v, want ErrCorrupt", err)
	}
}

// The children of a link or mount point in a JSON report are left out:
// they would be taken for its siblings.
func TestImportJSONLinkChildren(t *testing.T) {
	root := `C:\scan`
	if runtime.GOOS != "windows" {
		root = "/scan"
	}
	doc := `{"root":` + strconv.Quote(root) + `,"tree":{"name":"x","type":"dir","children":[` +
		`{"name":"l","type":"link","children":[{"name":"in-link","type":"file","size":5}]},` +
		`{"name":"m","type":"mount","children":[{"name":"in-mount","type":"file","size":7}]},` +
		`{"name":"z","type":"file","size":1}]}}`
	tr, _, err := ImportJSON(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	j := func(p ...string) string { return filepath.Join(append([]string{root}, p...)...) }
	for _, p := range []string{j("l"), j("m"), j("z")} {
		if _, ok := tr.Lookup(p); !ok {
			t.Errorf("%s missing", p)
		}
	}
	for _, p := range []string{j("in-link"), j("in-mount"), j("l", "in-link"), j("m", "in-mount")} {
		if _, ok := tr.Lookup(p); ok {
			t.Errorf("%s imported", p)
		}
	}
	if it, _ := tr.Node(tr.Root.ID); it.Size != 1 {
		t.Errorf("root size %d, want 1", it.Size)
	}
}

// A report that is too large, or has a name no file system allows, is
// refused before a tree is built.
func TestImportJSONLimits(t *testing.T) {
	long := `{"root":"/scan","tree":{"name":"/scan","type":"dir","children":[{"name":"` + strings.Repeat("n", maxName+1) + `","type":"file","size":1}]}}`
	if _, _, err := ImportJSON(strings.NewReader(long)); err == nil || !strings.Contains(err.Error(), "longer") {
		t.Errorf("a name of %d bytes: %v", maxName+1, err)
	}
	huge := io.MultiReader(strings.NewReader(`{"root":"/scan","version":"`), neverEnding('v'))
	if _, _, err := ImportJSON(huge); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("an endless report: %v", err)
	}
}

// neverEnding reads as an endless run of one byte.
type neverEnding byte

func (b neverEnding) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}

// chain returns a generator of levels folders, each in the one before
// (the first is the root), with a file in the last.
func chain(levels int) (int, func(int, *scan.Record)) {
	return levels + 1, func(i int, rec *scan.Record) {
		if i < levels {
			*rec = scan.Record{Name: "d", Flags: scan.RecDir | scan.RecListed, Children: 1}
			return
		}
		*rec = scan.Record{Name: "f", Size: 1, Alloc: 1}
	}
}

// Folders nested deeper than scan.MaxDepth are refused, when loading as
// when comparing (whose reading recurses: a crafted baseline nested
// millions of levels deep would exhaust the stack and crash Moraina).
func TestDeepNesting(t *testing.T) {
	file := func(levels int) []byte {
		n, gen := chain(levels)
		return craft(t, Meta{RootPath: `C:\deep`, OS: "windows", Files: 1, Dirs: int64(levels - 1)}, gzip.BestSpeed, n, gen)
	}
	deepest, tooDeep := file(scan.MaxDepth), file(scan.MaxDepth+1)
	if _, _, err := Load(bytes.NewReader(deepest)); err != nil {
		t.Fatalf("%d levels: %v", scan.MaxDepth, err)
	}
	if _, _, err := Load(bytes.NewReader(tooDeep)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("%d levels: %v, want ErrCorrupt", scan.MaxDepth+1, err)
	}
	// The current tree decides how the baseline is read: matched folders
	// (dir), a file where the baseline has a folder (skip), folders that
	// are gone.
	load := func(n int, gen func(int, *scan.Record)) *scan.Tree {
		tr, _, err := Load(bytes.NewReader(craft(t, Meta{RootPath: `C:\deep`, OS: "windows", Files: 1, Dirs: int64(n)}, 1, n, gen)))
		if err != nil {
			t.Fatal(err)
		}
		return tr
	}
	fileD := func(i int, rec *scan.Record) {
		if i == 0 {
			*rec = scan.Record{Flags: scan.RecDir | scan.RecListed, Children: 1}
			return
		}
		*rec = scan.Record{Name: "d", Size: 1, Alloc: 1}
	}
	cn, cgen := chain(100)
	an, agen := flat("a")
	for name, cur := range map[string]*scan.Tree{
		"matched": load(cn, cgen),
		"skipped": load(2, fileD),
		"gone":    load(an, agen),
	} {
		if _, _, err := Compare(cur, bytes.NewReader(deepest), true); err != nil {
			t.Errorf("%s, %d levels: %v", name, scan.MaxDepth, err)
		}
		if _, _, err := Compare(cur, bytes.NewReader(tooDeep), true); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s, %d levels: %v, want ErrCorrupt", name, scan.MaxDepth+1, err)
		}
	}
}
