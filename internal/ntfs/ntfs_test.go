package ntfs

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fixtures are the images made by testdata/mkfixtures.sh.
var fixtures = []string{"c4k", "c512", "c64k"}

var (
	imageMu    sync.Mutex
	imageCache = map[string][]byte{}
)

// Image returns the decompressed test image name (testdata/name.raw.gz).
func image(t testing.TB, name string) []byte {
	t.Helper()
	imageMu.Lock()
	defer imageMu.Unlock()
	if b, ok := imageCache[name]; ok {
		return b
	}
	f, err := os.Open(filepath.Join("testdata", name+".raw.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	imageCache[name] = b
	return b
}

// goldenEntry is one line of a golden listing made by ntfs-3g.
type goldenEntry struct {
	ino    uint64
	typ    string // f, d, l
	size   int64
	blocks int64
	nlink  int
	mtime  string // seconds.fraction
	target string
}

func readGolden(t *testing.T, name string) map[string]goldenEntry {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name+".golden.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	out := map[string]goldenEntry{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		p := strings.Split(sc.Text(), "\t")
		if len(p) != 8 {
			t.Fatalf("bad golden line %q", sc.Text())
		}
		ino, _ := strconv.ParseUint(p[0], 10, 64)
		size, _ := strconv.ParseInt(p[2], 10, 64)
		blocks, _ := strconv.ParseInt(p[3], 10, 64)
		nlink, _ := strconv.Atoi(p[4])
		out[p[6]] = goldenEntry{ino, p[1], size, blocks, nlink, p[5], p[7]}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// walked is a file found by walking the table from the root.
type walked struct {
	rec uint32
	f   *File
}

// walk lists every path below the root, as ntfs-3g's find would.
func walk(tab *Table) map[string]walked {
	kids := map[uint32][]struct {
		name string
		rec  uint32
	}{}
	for rec := range tab.Files {
		if !tab.Files[rec].InUse() || rec == RootRecord {
			continue
		}
		tab.Names(uint32(rec), func(n NameRef) {
			kids[n.Parent] = append(kids[n.Parent], struct {
				name string
				rec  uint32
			}{n.Name, uint32(rec)})
		})
	}
	out := map[string]walked{}
	var visit func(dir uint32, prefix string, depth int)
	visit = func(dir uint32, prefix string, depth int) {
		if depth > 100 {
			return
		}
		for _, k := range kids[dir] {
			p := prefix + k.name
			f := &tab.Files[k.rec]
			out[p] = walked{k.rec, f}
			if f.IsDir() && !f.IsLink() {
				visit(k.rec, p+"/", depth+1)
			}
		}
	}
	visit(RootRecord, "", 0)
	return out
}

func readTable(t testing.TB, name string) (*Volume, *Table) {
	t.Helper()
	v, err := Open(bytes.NewReader(image(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	tab, err := v.ReadTable(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return v, tab
}

// filetimeString formats a FILETIME like find's %T@.
func filetimeString(ft int64) string {
	s := UnixSeconds(ft)
	frac := (ft - filetimeUnixEpoch) % filetimePerSecond
	if frac < 0 {
		frac += filetimePerSecond
	}
	return fmt.Sprintf("%d.%07d", s, frac)
}

func TestGolden(t *testing.T) {
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			v, tab := readTable(t, name)
			t.Logf("sector %d, cluster %d, record %d, %d records, %d MFT runs, %d skipped",
				v.SectorSize, v.ClusterSize, v.RecordSize, v.Records(), len(v.runs), tab.Skipped)
			if tab.Skipped != 0 {
				t.Errorf("%d records skipped as damaged", tab.Skipped)
			}
			golden := readGolden(t, name)
			got := walk(tab)
			for path, g := range golden {
				w, ok := got[path]
				if !ok {
					t.Errorf("%s: missing", path)
					continue
				}
				f := w.f
				if uint64(w.rec) != g.ino {
					t.Errorf("%s: record %d, ntfs-3g inode %d", path, w.rec, g.ino)
				}
				if gs := g.mtime[:min(len(g.mtime), len(filetimeString(f.MTime)))]; filetimeString(f.MTime) != gs {
					t.Errorf("%s: mtime %s, ntfs-3g %s", path, filetimeString(f.MTime), g.mtime)
				}
				switch g.typ {
				case "d":
					if !f.IsDir() || f.IsLink() {
						t.Errorf("%s: want a folder, dir=%v link=%v", path, f.IsDir(), f.IsLink())
					}
				case "l":
					checkLink(t, tab, path, w, g)
				case "f":
					if f.IsDir() || f.IsLink() {
						t.Errorf("%s: want a file, dir=%v link=%v", path, f.IsDir(), f.IsLink())
					}
					if f.Size != g.size {
						t.Errorf("%s: size %d, ntfs-3g %d", path, f.Size, g.size)
					}
					want := g.blocks * 512
					onDisk := f.Total
					if f.Resident() {
						onDisk = (f.Size + 511) / 512 * 512 // how ntfs-3g counts resident data
					}
					if onDisk != want {
						t.Errorf("%s: on disk %d (alloc %d, sparse %v), ntfs-3g %d", path, onDisk, f.Alloc, f.Sparse(), want)
					}
					n := 0
					tab.Names(w.rec, func(NameRef) { n++ })
					if n != g.nlink {
						t.Errorf("%s: %d names, ntfs-3g %d links", path, n, g.nlink)
					}
				}
			}
			for path, w := range got {
				if _, ok := golden[path]; !ok && w.rec >= FirstUserRecord && !strings.HasPrefix(path, "$") {
					t.Errorf("%s: not in the ntfs-3g listing", path)
				}
			}
		})
	}
}

// checkLink checks a symlink, junction or mount point against ntfs-3g,
// which shows absolute targets below its mount point /mnt/v.
func checkLink(t *testing.T, tab *Table, path string, w walked, g goldenEntry) {
	t.Helper()
	f := w.f
	if strings.HasSuffix(path, "posix-link") {
		// ntfs-3g's own kind of symlink: whatever it is, it must not be a
		// folder to descend into.
		if f.IsDir() && !f.IsLink() {
			t.Errorf("%s: a folder", path)
		}
		return
	}
	if !f.IsLink() {
		t.Fatalf("%s: not a link (attrs %#x, tag %#x)", path, f.Attrs, f.Tag)
	}
	want := map[string]string{
		"reparse/abs-link":   `C:\reparse\target\t.txt`,
		"reparse/rel-link":   `target\t.txt`,
		"reparse/dir-link":   `..\names`,
		"reparse/junction":   `C:\reparse\target`,
		"reparse/mountpoint": `\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\`,
	}[path]
	if got := tab.Target(w.rec); got != want {
		t.Errorf("%s: target %q, want %q (ntfs-3g: %q)", path, got, want, g.target)
	}
}

func TestOpenErrors(t *testing.T) {
	img := image(t, "c4k")
	for name, mod := range map[string]func(b []byte){
		"signature":   func(b []byte) { b[3] = 'X' },
		"sector size": func(b []byte) { b[0x0B], b[0x0C] = 3, 0 },
		"cluster":     func(b []byte) { b[0x0D] = 0 },
		"record size": func(b []byte) { b[0x40] = 0 },
		"mft lcn":     func(b []byte) { clear(b[0x30:0x38]) },
	} {
		b := append([]byte(nil), img[:1<<20]...)
		mod(b)
		if _, err := Open(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := Open(bytes.NewReader(img[:100])); err == nil {
		t.Error("short image: no error")
	}
}

func TestCancel(t *testing.T) {
	v, err := Open(bytes.NewReader(image(t, "c4k")))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := v.ReadTable(ctx, nil); err == nil {
		t.Fatal("no error after cancel")
	}
}

func TestReadInt(t *testing.T) {
	for _, c := range []struct {
		b    []byte
		want int64
	}{
		{[]byte{0x01}, 1},
		{[]byte{0xFF}, -1},
		{[]byte{0x00, 0x80}, -32768},
		{[]byte{0x34, 0x12}, 0x1234},
		{[]byte{0, 0, 0, 0, 0, 0, 0, 0x80}, -1 << 63},
	} {
		if got := readInt(c.b); got != c.want {
			t.Errorf("readInt(% x) = %d, want %d", c.b, got, c.want)
		}
	}
}

func BenchmarkParse(b *testing.B) {
	img := image(b, "c4k")
	v, err := Open(bytes.NewReader(img))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := v.ReadTable(context.Background(), nil); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(v.Records())*float64(b.N)/b.Elapsed().Seconds(), "records/s")
}

// BenchmarkParseChunk parses the MFT of the largest fixture on one core,
// without I/O: the parser's own speed.
func BenchmarkParseChunk(b *testing.B) {
	v, err := Open(bytes.NewReader(image(b, "c512")))
	if err != nil {
		b.Fatal(err)
	}
	mft := make([]byte, v.MFTSize)
	if err := v.readVirtual(mft, 0); err != nil {
		b.Fatal(err)
	}
	buf := make([]byte, len(mft))
	used := 0
	b.ReportAllocs()
	for b.Loop() {
		copy(buf, mft) // parsing undoes the fixups in place
		used = len(v.parseChunk(buf, 0, v.MFTSize, false).Records)
	}
	b.ReportMetric(float64(v.Records())*float64(b.N)/b.Elapsed().Seconds(), "records/s")
	b.ReportMetric(float64(used), "used")
}

func TestIsWofName(t *testing.T) {
	enc := func(s string) []byte {
		b := make([]byte, 0, 2*len(s))
		for _, r := range s {
			b = append(b, byte(r), byte(r>>8))
		}
		return b
	}
	for name, want := range map[string]bool{"WofCompressedData": true, "Zone.Identifier": false, "WofCompressedDatb": false, "": false} {
		if got := isWofName(enc(name)); got != want {
			t.Errorf("isWofName(%q) = %v", name, got)
		}
	}
}

func TestVolumeSize(t *testing.T) {
	for _, name := range []string{"c4k", "c512", "c64k"} {
		img := image(t, name)
		v, err := Open(bytes.NewReader(img))
		if err != nil {
			t.Fatal(err)
		}
		// The image is the whole filesystem: its size is what the boot
		// sector gives, plus at most the backup boot sector's cluster.
		if v.Size <= 0 || v.Size > int64(len(img)) || int64(len(img))-v.Size > int64(v.ClusterSize) {
			t.Errorf("%s: size %d, image %d", name, v.Size, len(img))
		}
	}
}

// A damaged record whose sparse runs add up to more clusters than an
// int64 can count bytes of does not get a negative size.
func TestAllocatedOverflow(t *testing.T) {
	runs := make([]byte, 0, 801)
	for range 100 {
		runs = append(runs, 0x16, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x01) // 2^48-1 clusters, allocated
	}
	runs = append(runs, 0)
	r := Record{cluster: 1 << 20}
	a := attr{typ: attrData, nonRes: true, lastVCN: 1<<20 - 1, runs: runs, alloc: 1 << 40, size: 1 << 40, total: 1 << 40}
	if err := r.add(&a); err != nil {
		t.Fatal(err)
	}
	if r.Data.Total != 1<<40 {
		t.Fatalf("Total = %d, want %d", r.Data.Total, int64(1<<40))
	}
	if got := mulSat(1<<40, 1<<30); got != math.MaxInt64 {
		t.Errorf("mulSat overflow = %d", got)
	}
}

// Extension records are merged into their base record only while it is
// the same file (sequence number), also when they are read before it.
func TestExtensionSeq(t *testing.T) {
	tab := &Table{Files: make([]File, 32)}
	for i := range tab.Files {
		tab.Files[i].first = -1
	}
	name := func(s string) []Name { return []Name{{Name: s, Parent: RootRecord, Namespace: NamespaceWin32}} }
	add := func(r Record) {
		t.Helper()
		if err := tab.add(&r); err != nil {
			t.Fatal(err)
		}
	}
	add(Record{Num: RootRecord, Seq: 5, Dir: true})
	add(Record{Num: 27, Extension: true, Base: 21, BaseSeq: 5, Names: name("early")}) // before its base
	add(Record{Num: 28, Extension: true, Base: 22, BaseSeq: 1, Names: name("orphan")})
	add(Record{Num: 20, Seq: 3, Names: name("a")})
	add(Record{Num: 25, Extension: true, Base: 20, BaseSeq: 2, Names: name("stale")})
	add(Record{Num: 26, Extension: true, Base: 20, BaseSeq: 3, Names: name("ext")})
	add(Record{Num: 21, Seq: 5, Names: name("b")})
	if err := tab.addEarly(); err != nil {
		t.Fatal(err)
	}
	names := func(rec uint32) []string {
		var out []string
		tab.Names(rec, func(n NameRef) { out = append(out, n.Name) })
		slices.Sort(out)
		return out
	}
	if got := names(20); !slices.Equal(got, []string{"a", "ext"}) {
		t.Errorf("record 20: %v, want [a ext] (not the stale extension)", got)
	}
	if got := names(21); !slices.Equal(got, []string{"b", "early"}) {
		t.Errorf("record 21: %v, want [b early]", got)
	}
	if got := names(22); len(got) != 0 || tab.Files[22].InUse() {
		t.Errorf("record 22 (no base record): %v", got)
	}
}
