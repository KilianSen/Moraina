package scan

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"moraina/internal/ntfs"
	"moraina/internal/patterns"
)

var (
	mftImageMu sync.Mutex
	mftImages  = map[string][]byte{}
)

// mftImage returns a decompressed NTFS test image from internal/ntfs.
func mftImage(t testing.TB, name string) []byte {
	t.Helper()
	mftImageMu.Lock()
	defer mftImageMu.Unlock()
	if b, ok := mftImages[name]; ok {
		return b
	}
	f, err := os.Open(filepath.Join("..", "ntfs", "testdata", name+".raw.gz"))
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
	mftImages[name] = b
	return b
}

// useImage makes scans read the MFT of an image, with the scan root at
// rel below the image's root, until the test ends.
func useImage(t *testing.T, r io.ReaderAt, rel ...string) {
	t.Helper()
	old, oldRoot := openMFTHook, autoMFTRoot
	openMFTHook = func(string) (*mftSource, error) {
		return &mftSource{r: r, close: func() {}, device: "image", rel: rel}, nil
	}
	autoMFTRoot = func(string) bool { return true }
	t.Cleanup(func() { openMFTHook, autoMFTRoot = old, oldRoot })
}

// scanImage scans an image to the end and returns the scan.
func scanImage(t *testing.T, name string, rel ...string) *Scan {
	t.Helper()
	return scanImageWith(t, func(string) Options { return Options{} }, name, rel...)
}

// scanImageWith is scanImage with the options opts returns for the scan
// root (a temporary folder standing for the image's root).
func scanImageWith(t *testing.T, opts func(root string) Options, name string, rel ...string) *Scan {
	t.Helper()
	useImage(t, bytes.NewReader(mftImage(t, name)), rel...)
	root := t.TempDir()
	s, err := Start(root, 1, opts(root))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Idle():
	case <-time.After(30 * time.Second):
		t.Fatal("scan did not finish")
	}
	return s
}

// nodeAt returns the node at the slash-separated path below the root.
func nodeAt(t *testing.T, tr *Tree, path string) *Node {
	t.Helper()
	n := tr.Root
	for name := range strings.SplitSeq(path, "/") {
		var next *Node
		for _, c := range n.children {
			if c.Name == name {
				next = c
			}
		}
		if next == nil {
			t.Fatalf("%s: no %q", path, name)
		}
		n = next
	}
	return n
}

func TestMFTScan(t *testing.T) {
	for _, img := range []string{"c4k", "c512", "c64k"} {
		t.Run(img, func(t *testing.T) {
			s := scanImage(t, img)
			p := s.Progress()
			if p.Method != "mft" || !p.Done || p.Cancelled || s.MFTFallback() != "" {
				t.Fatalf("progress %+v, fallback %q", p, s.MFTFallback())
			}
			tr := s.Tree
			checkTotals(t, tr.Root)
			if p.Files != tr.Root.files.Load() || p.Bytes != tr.Root.Size() {
				t.Errorf("progress %d files %d bytes, root %d, %d", p.Files, p.Bytes, tr.Root.files.Load(), tr.Root.Size())
			}
			for i, n := range tr.nodes {
				if n.ID != uint32(i) {
					t.Fatalf("node %d has ID %d", i, n.ID)
				}
			}

			// Hard links: listed everywhere, allocated once.
			links := nodeAt(t, tr, "links")
			if got, want := links.Size(), int64(3*10000+121*5000); got != want {
				t.Errorf("links size %d, want %d", got, want)
			}
			cs := int64(map[string]int{"c4k": 4096, "c512": 512, "c64k": 65536}[img])
			round := func(n int64) int64 { return (n + cs - 1) / cs * cs }
			if got, want := links.Alloc(), round(10000)+round(5000); got != want {
				t.Errorf("links alloc %d, want %d", got, want)
			}
			if got := links.files.Load(); got != 3+121 {
				t.Errorf("links files %d, want 124", got)
			}

			// Reparse points: links, never followed, with targets.
			for path, want := range map[string]string{
				"reparse/junction":   `C:\reparse\target`,
				"reparse/mountpoint": `\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\`,
				"reparse/rel-link":   `target\t.txt`,
				"reparse/dir-link":   `..\names`,
			} {
				n := nodeAt(t, tr, path)
				if !n.has(flagLink) || n.IsDir() || len(n.children) != 0 || n.Size() != 0 {
					t.Errorf("%s: flags %#x, %d children, size %d", path, n.flags.Load(), len(n.children), n.Size())
				}
				if got := tr.linkTargets[n.ID]; got != want {
					t.Errorf("%s: target %q, want %q", path, got, want)
				}
			}

			// Sizes: alternate data streams are not counted; sparse files
			// count what is allocated.
			if n := nodeAt(t, tr, "ads/file.txt"); n.Size() != 5 {
				t.Errorf("ads/file.txt size %d, want 5", n.Size())
			}
			if n := nodeAt(t, tr, "sparse/holes.bin"); n.Size() != 20<<20 || n.Alloc() != 2*round(4096) {
				t.Errorf("sparse/holes.bin size %d alloc %d", n.Size(), n.Alloc())
			}
			if n := nodeAt(t, tr, "small/resident"); n.Size() != 600 || n.Alloc() != 600 {
				t.Errorf("small/resident size %d alloc %d, want 600, 600", n.Size(), n.Alloc())
			}
			if n := nodeAt(t, tr, "small/tiny"); n.MTime() != 981173106 {
				t.Errorf("small/tiny mtime %d", n.MTime())
			}
			if img != "c64k" {
				if n := nodeAt(t, tr, "compressed/c1.txt"); n.Size() != 200000 || n.Alloc() >= 200000 {
					t.Errorf("compressed/c1.txt size %d alloc %d, want compressed", n.Size(), n.Alloc())
				}
			}

			// Metafiles appear under the root of a volume scan.
			mft := nodeAt(t, tr, "$MFT")
			if mft.Size() <= 0 || mft.Alloc() < mft.Size() {
				t.Errorf("$MFT size %d alloc %d", mft.Size(), mft.Alloc())
			}
			if n := nodeAt(t, tr, "$Extend"); !n.IsDir() {
				t.Error("$Extend is not a folder")
			}

			deep := nodeAt(t, tr, "deep")
			if deep.dirs.Load() != 40 || deep.files.Load() != 1 {
				t.Errorf("deep: %d dirs, %d files", deep.dirs.Load(), deep.files.Load())
			}
			if n := nodeAt(t, tr, "names/Grüße – 日本語 – 😀.txt"); n.Size() != 8 {
				t.Errorf("unicode name size %d", n.Size())
			}
		})
	}
}

// checkTotals checks that every folder's totals are the sums of its
// children's, recursively.
func checkTotals(t *testing.T, n *Node) {
	t.Helper()
	var size, alloc, files, dirs int64
	for _, c := range n.children {
		if c.Parent != n {
			t.Fatalf("%s: wrong parent", c.Name)
		}
		size += c.Size()
		alloc += c.Alloc()
		switch {
		case c.has(flagLink), c.has(flagExcluded): // count nothing
		case c.IsDir():
			checkTotals(t, c)
			files += c.files.Load()
			dirs += c.dirs.Load() + 1
		default:
			files++
		}
	}
	if size != n.Size() || alloc != n.Alloc() || files != n.files.Load() || dirs != n.dirs.Load() {
		t.Errorf("%s: totals %d/%d/%d/%d, children sum to %d/%d/%d/%d", n.Name,
			n.Size(), n.Alloc(), n.files.Load(), n.dirs.Load(), size, alloc, files, dirs)
	}
	if n.IsDir() && !n.has(flagLink) && !n.has(flagCloud) && !n.has(flagExcluded) && !n.has(flagListed) {
		t.Errorf("%s: not marked listed", n.Name)
	}
}

func TestMFTSubfolder(t *testing.T) {
	s := scanImage(t, "c4k", "LINKS") // case-insensitive, like Windows
	if s.Progress().Method != "mft" {
		t.Fatalf("method %q, fallback %q", s.Progress().Method, s.MFTFallback())
	}
	root := s.Tree.Root
	if len(root.children) != 3 || root.files.Load() != 124 || root.dirs.Load() != 3 {
		t.Errorf("links: %d children, %d files, %d dirs", len(root.children), root.files.Load(), root.dirs.Load())
	}
	checkTotals(t, root)

	s = scanImage(t, "c4k", "deep", "level1", "level2")
	if s.Tree.Root.dirs.Load() != 38 {
		t.Errorf("deep/level1/level2: %d dirs, want 38", s.Tree.Root.dirs.Load())
	}
}

func TestMFTFallback(t *testing.T) {
	// A root the MFT does not have: the scan lists the (empty) folder.
	s := scanImage(t, "c4k", "no such folder")
	if p := s.Progress(); p.Method != "listing" || !p.Done || s.MFTFallback() == "" {
		t.Errorf("progress %+v, fallback %q", p, s.MFTFallback())
	}
	// A link on the way.
	s = scanImage(t, "c4k", "reparse", "junction")
	if s.Progress().Method != "listing" {
		t.Error("scanned through a junction")
	}
	// A damaged volume.
	img := append([]byte(nil), mftImage(t, "c4k")...)
	img[3] = 'X'
	useImage(t, bytes.NewReader(img))
	s, err := Start(t.TempDir(), 1, Options{})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	if s.Progress().Method != "listing" || !strings.Contains(s.MFTFallback(), "NTFS") {
		t.Errorf("method %q, fallback %q", s.Progress().Method, s.MFTFallback())
	}
}

func TestMFTOptions(t *testing.T) {
	useImage(t, bytes.NewReader(mftImage(t, "c4k")))
	for _, o := range []Options{{Method: MethodListing}, {StdLister: true}} {
		s, err := Start(t.TempDir(), 1, o)
		if err != nil {
			t.Fatal(err)
		}
		<-s.Idle()
		if p := s.Progress(); p.Method != "listing" {
			t.Errorf("%+v: method %q", o, p.Method)
		}
	}
	if _, err := Start(t.TempDir(), 1, Options{Method: MethodMFT, StdLister: true}); !errors.Is(err, ErrMFTUnavailable) {
		t.Errorf("forced MFT with the std lister: %v", err)
	}
	openMFTHook = func(string) (*mftSource, error) { return nil, errors.New("denied") }
	if _, err := Start(t.TempDir(), 1, Options{Method: MethodMFT}); !errors.Is(err, ErrMFTUnavailable) {
		t.Errorf("forced MFT, cannot open: %v", err)
	}
	for in, want := range map[string]Method{"": MethodAuto, "auto": MethodAuto, "mft": MethodMFT, "listing": MethodListing} {
		if got, err := ParseMethod(in); err != nil || got != want {
			t.Errorf("ParseMethod(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := ParseMethod("fast"); err == nil {
		t.Error("ParseMethod accepted fast")
	}
}

// slowReader blocks reads until released, to cancel a scan mid-read.
type slowReader struct {
	r       io.ReaderAt
	started chan struct{}
	release chan struct{}
	once    sync.Once
	n       int
	mu      sync.Mutex
}

func (s *slowReader) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	s.n++
	n := s.n
	s.mu.Unlock()
	if n > 2 { // after the boot sector and $MFT
		s.once.Do(func() { close(s.started) })
		<-s.release
	}
	return s.r.ReadAt(p, off)
}

func TestMFTCancel(t *testing.T) {
	sr := &slowReader{r: bytes.NewReader(mftImage(t, "c4k")), started: make(chan struct{}), release: make(chan struct{})}
	useImage(t, sr)
	s, err := Start(t.TempDir(), 1, Options{})
	if err != nil {
		t.Fatal(err)
	}
	<-sr.started
	if p := s.Progress(); !strings.Contains(p.Current, "master file table") || p.Method != "mft" {
		t.Errorf("while reading: %+v", p)
	}
	s.Cancel()
	<-s.Done()
	close(sr.release)
	select {
	case <-s.Idle():
	case <-time.After(10 * time.Second):
		t.Fatal("not idle after cancel")
	}
	p := s.Progress()
	if !p.Cancelled || p.Method != "mft" || len(s.Tree.Root.children) != 0 {
		t.Errorf("after cancel: %+v, %d children", p, len(s.Tree.Root.children))
	}
	if info, _ := s.Tree.Subtree(0); !info.Unscanned {
		t.Error("a cancelled MFT scan does not report the root unscanned")
	}
}

func BenchmarkMFTScan(b *testing.B) {
	img := mftImage(b, "c4k")
	old, oldRoot := openMFTHook, autoMFTRoot
	defer func() { openMFTHook, autoMFTRoot = old, oldRoot }()
	openMFTHook = func(string) (*mftSource, error) {
		return &mftSource{r: bytes.NewReader(img), close: func() {}, device: "image"}, nil
	}
	autoMFTRoot = func(string) bool { return true }
	root := b.TempDir()
	b.ReportAllocs()
	for b.Loop() {
		s, err := Start(root, 1, Options{})
		if err != nil {
			b.Fatal(err)
		}
		<-s.Idle()
	}
}

func TestCompareTrees(t *testing.T) {
	a := scanImage(t, "c4k").Tree
	b := scanImage(t, "c4k").Tree
	if c := CompareTrees(a, b, 0); c.Count != 0 || c.A != c.B {
		t.Fatalf("same image: %d differences %+v", c.Count, c.Diffs)
	}
	// The 512-byte cluster image has the same files but other
	// allocations, and its own fragmentation files.
	c512 := scanImage(t, "c512").Tree
	c := CompareTrees(a, c512, 5)
	if c.Count == 0 || len(c.Diffs) != 5 {
		t.Fatalf("c4k vs c512: %d differences, %d listed", c.Count, len(c.Diffs))
	}
	for i := 1; i < len(c.Diffs); i++ {
		if c.Diffs[i].weight() > c.Diffs[i-1].weight() {
			t.Errorf("not sorted: %+v", c.Diffs)
		}
	}
	found := false
	for _, d := range CompareTrees(a, c512, 0).Diffs {
		if strings.HasPrefix(d.Path, "links") && d.A.Alloc == 12288 && d.B.Alloc == 10240 && d.A.Size == 10000 {
			found = true
		}
	}
	if !found {
		t.Error("the hard-linked data.bin: allocation difference not reported")
	}
}

func TestMFTExclude(t *testing.T) {
	var small string
	s := scanImageWith(t, func(root string) Options {
		small = filepath.Join(root, "small")
		// Names match case-insensitively where the platform does
		// (NewExcluder folds on Windows and macOS only).
		deep := "deep"
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			deep = "DEEP"
		}
		return Options{Exclude: NewExcluder([]string{deep, "*.txt", small})}
	}, "c4k")
	if p := s.Progress(); p.Method != "mft" {
		t.Fatalf("method %q, fallback %q", p.Method, s.MFTFallback())
	}
	tr := s.Tree
	checkTotals(t, tr.Root)
	// Excluded folders (by name, case-insensitively, and by path) are
	// listed and marked, but neither read nor counted.
	for _, name := range []string{"deep", "small"} {
		n := nodeAt(t, tr, name)
		if !n.has(flagExcluded) || !n.IsDir() || len(n.children) != 0 || n.Size() != 0 || n.dirs.Load() != 0 {
			t.Errorf("%s: flags %#x, %d children, size %d", name, n.flags.Load(), len(n.children), n.Size())
		}
	}
	// Excluded files are left out everywhere.
	var walk func(n *Node)
	walk = func(n *Node) {
		for _, c := range n.children {
			if !c.IsDir() && strings.HasSuffix(strings.ToLower(c.Name), ".txt") {
				t.Errorf("excluded file %s listed", tr.Path(c.ID))
			}
			walk(c)
		}
	}
	walk(tr.Root)

	// The totals are those of a full scan less what was excluded.
	full := scanImage(t, "c4k")
	if s.Tree.Root.dirs.Load() >= full.Tree.Root.dirs.Load() || s.Tree.Root.files.Load() >= full.Tree.Root.files.Load() {
		t.Errorf("excluding changed nothing: %d/%d dirs, %d/%d files",
			s.Tree.Root.dirs.Load(), full.Tree.Root.dirs.Load(), s.Tree.Root.files.Load(), full.Tree.Root.files.Load())
	}
}

func TestMFTHidden(t *testing.T) {
	s := scanImage(t, "c4k")
	tr := s.Tree
	// The NTFS metafiles are hidden and system files.
	for _, name := range []string{"$MFT", "$LogFile", "$Bitmap"} {
		if n := nodeAt(t, tr, name); !n.has(flagHidden) {
			t.Errorf("%s: not hidden", name)
		}
	}
	for _, path := range []string{"small", "small/tiny", "deep", "ads/file.txt"} {
		if n := nodeAt(t, tr, path); n.has(flagHidden) {
			t.Errorf("%s: hidden", path)
		}
	}
	// Hiding hidden items leaves the metafiles out of the rows.
	tr.SetShowHidden(false)
	for _, r := range tr.Rows(map[uint32]bool{tr.Root.ID: true}, ModeSize, 1000) {
		if strings.HasPrefix(r.Name, "$") {
			t.Errorf("row %s listed with hidden items hidden", r.Name)
		}
	}
}

func TestMFTFallsBackForOptions(t *testing.T) {
	useImage(t, bytes.NewReader(mftImage(t, "c4k")))
	for _, o := range []Options{{FollowLinks: true}, {ReadCloud: true}} {
		s, err := Start(t.TempDir(), 1, o)
		if err != nil {
			t.Fatal(err)
		}
		<-s.Idle()
		if p := s.Progress(); p.Method != "listing" {
			t.Errorf("%+v: method %q", o, p.Method)
		}
	}
}

func TestMFTRules(t *testing.T) {
	// A user rule tags the "deep" folder; with the built-in rules nothing
	// does.
	user := []byte(`[{"id": "test-deep", "name": "Deep", "category": "cache", "safety": "safe",
		"description": "test", "match": {"dirs": ["deep"]}}]`)
	set := patterns.CompileSet(user, nil, patterns.HostEnv())
	if len(set.Errors) != 0 {
		t.Fatal(set.Errors)
	}
	s := scanImageWith(t, func(string) Options { return Options{Rules: set.Matcher} }, "c4k")
	deep := nodeAt(t, s.Tree, "deep")
	if tag := deep.tag(); tag == 0 || s.Tree.Rules()[tag-1].ID != "test-deep" {
		t.Errorf("deep: tag %d", tag)
	}
	if n := nodeAt(t, scanImage(t, "c4k").Tree, "deep"); n.tag() != 0 {
		t.Errorf("deep tagged %d by the built-in rules", n.tag())
	}
}

// TestFileSizesCloud: a dehydrated cloud file (OneDrive's are sparse, its
// header's allocated size is the full size) takes only what is allocated;
// a WOF-compressed file takes its WofCompressedData stream, not its other
// named streams.
func TestFileSizesCloud(t *testing.T) {
	vol, err := ntfs.Open(bytes.NewReader(mftImage(t, "c4k")))
	if err != nil {
		t.Fatal(err)
	}
	tab, err := vol.ReadTable(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	const rec = 1975 // sparse/empty-sparse.bin, see c4k.golden.tsv
	f := tab.Files[rec]
	if f.Size != 1<<20 || f.Alloc != 1<<20 || f.Total != 0 || !f.Sparse() {
		t.Fatalf("fixture: size %d alloc %d total %d sparse %v", f.Size, f.Alloc, f.Total, f.Sparse())
	}
	f.Attrs |= ntfs.AttrRecallOnDataAccess | ntfs.AttrSparse
	if size, alloc, cloud := fileSizes(&f, 0, false); size != 1<<20 || alloc != 0 || !cloud {
		t.Errorf("dehydrated cloud file: size %d alloc %d cloud %v, want 1 MiB, 0, true", size, alloc, cloud)
	}
	f.Attrs = ntfs.AttrOffline
	if _, alloc, cloud := fileSizes(&f, 0, false); alloc != 0 || !cloud {
		t.Errorf("offline sparse file: alloc %d cloud %v", alloc, cloud)
	}
	// A cloud file that is not sparse keeps what the header says.
	plain := ntfs.File{Size: 5000, Alloc: 8192, Total: 8192, Attrs: ntfs.AttrRecallOnDataAccess}
	if _, alloc, _ := fileSizes(&plain, 0, false); alloc != 8192 {
		t.Errorf("hydrated cloud file: alloc %d, want 8192", alloc)
	}

	wof := ntfs.File{Size: 2_000_000, Tag: wofTag, Streams: 135168 + 4096}
	if _, alloc, _ := fileSizes(&wof, 135168, false); alloc != 135168 {
		t.Errorf("WOF file: alloc %d, want 135168 (without Zone.Identifier)", alloc)
	}
}

// TestMFTDamagedFolders: in a damaged MFT a folder can have names in two
// folders or lie inside itself; it is read once, not twice or forever.
func TestMFTDamagedFolders(t *testing.T) {
	vol, err := ntfs.Open(bytes.NewReader(mftImage(t, "c4k")))
	if err != nil {
		t.Fatal(err)
	}
	tab, err := vol.ReadTable(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	idx := indexFolders(tab)
	deep, err := findRecord(tab, idx, []string{"deep"})
	if err != nil {
		t.Fatal(err)
	}
	links, err := findRecord(tab, idx, []string{"links"})
	if err != nil {
		t.Fatal(err)
	}
	// deep holds the root (a loop) and links holds deep (a second name).
	extra := map[uint32][]kid{deep: {{"loop", ntfs.RootRecord}}, links: {{"deep2", deep}}}
	var kids []kid
	start := make([]uint32, len(idx.start))
	for rec := range len(idx.start) - 1 {
		start[rec] = uint32(len(kids))
		kids = append(kids, idx.of(uint32(rec))...)
		kids = append(kids, extra[uint32(rec)]...)
	}
	start[len(start)-1] = uint32(len(kids))
	damaged := &folders{start: start, kids: kids}

	s := scanImage(t, "c4k") // the undamaged tree, for its totals
	want := s.Tree.Root.files.Load()
	s2 := &Scan{Tree: newTree(t.TempDir()), ctx: t.Context()}
	done := make(chan error, 1)
	go func() { done <- s2.buildMFT(tab, damaged, ntfs.RootRecord) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("building a looping tree does not end")
	}
	checkTotals(t, s2.Tree.Root)
	if got := s2.Tree.Root.files.Load(); got != want {
		t.Errorf("%d files, want %d (each once)", got, want)
	}
	for _, path := range []string{"deep/loop", "links/deep2"} {
		if n := nodeAt(t, s2.Tree, path); !n.has(flagErr) || len(n.children) != 0 {
			t.Errorf("%s: flags %#x, %d children", path, n.flags.Load(), len(n.children))
		}
	}
}

// The 0x40000 attribute alone does not make a folder a cloud folder: on
// disk it is set on ordinary folders too (seen on C:\Users\<name> and
// Program Files); only a cloud files reparse point with it is one.
func TestCloudFolder(t *testing.T) {
	for _, c := range []struct {
		attrs uint32
		tag   uint32
		want  bool
	}{
		{ntfs.AttrRecallOnOpen, 0, false},
		{ntfs.AttrRecallOnOpen | ntfs.AttrReparsePoint, 0xA000000C, false}, // a symlink
		{ntfs.AttrRecallOnOpen | ntfs.AttrReparsePoint, 0x9000001A, true},  // IO_REPARSE_TAG_CLOUD
		{ntfs.AttrRecallOnOpen | ntfs.AttrReparsePoint, 0x9000601A, true},  // IO_REPARSE_TAG_CLOUD_6 (OneDrive)
		{ntfs.AttrReparsePoint, 0x9000601A, false},                         // a hydrated folder
	} {
		f := &ntfs.File{Attrs: c.attrs, Tag: c.tag}
		if got := cloudFolder(f); got != c.want {
			t.Errorf("attrs %#x tag %#x: %v, want %v", c.attrs, c.tag, got, c.want)
		}
	}
}

// A table without a root folder (fewer than 6 records, from a damaged
// MFT) is an error, so that the scan lists folders instead, not a panic.
func TestMFTTinyTable(t *testing.T) {
	for _, n := range []int{0, 3, ntfs.RootRecord + 1} {
		tab := &ntfs.Table{Files: make([]ntfs.File, n)}
		idx := indexFolders(tab)
		for _, rel := range [][]string{nil, {"x"}} {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%d records, %q: panic: %v", n, rel, r)
					}
				}()
				if _, err := findRecord(tab, idx, rel); err == nil {
					t.Errorf("%d records, %q: no error", n, rel)
				}
			}()
		}
	}
}

// A live refresh of the root of an MFT scan keeps the NTFS metafiles,
// which a folder listing never shows, and lists nothing below them.
func TestRefreshKeepsMFTMetafiles(t *testing.T) {
	s := scanImage(t, "c4k")
	tr := s.Tree
	root := tr.RootPath
	tr.mu.RLock()
	kids := slices.Clone(tr.Root.children)
	tr.mu.RUnlock()
	// Mirror every other root entry on disk, as a real volume root has them.
	meta := map[string]int64{}
	for _, c := range kids {
		if c.has(flagMeta) {
			meta[c.Name] = c.Size()
			continue
		}
		p := filepath.Join(root, c.Name)
		if c.IsDir() && !c.has(flagLink) {
			mkdir(t, p)
		} else if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"$MFT", "$LogFile", "$Bitmap", "$Extend"} {
		if _, ok := meta[name]; !ok {
			t.Fatalf("%s is not marked as a metafile", name)
		}
	}
	write(t, filepath.Join(root, "new.txt"), 1)
	if _, err := s.Refresh([]Dirty{{Path: root, Subtree: true}, {Path: filepath.Join(root, "$Extend", "$UsnJrnl")}}); err != nil {
		t.Fatal(err)
	}
	for name, size := range meta {
		c := childNamed(tr.Root, name)
		switch {
		case c == nil:
			t.Errorf("%s dropped by the refresh", name)
		case c.Size() != size:
			t.Errorf("%s: size %d after the refresh, %d before", name, c.Size(), size)
		}
	}
	if childNamed(tr.Root, "new.txt") == nil {
		t.Error("new.txt not added")
	}
	checkTotals(t, tr.Root)
}

// Hard links in an MFT scan are known by file: removing the link that
// carries the allocation hands it to another link, so the folder keeps
// its allocation while the data is on disk.
func TestMFTHardLinkCarrier(t *testing.T) {
	s := scanImage(t, "c4k")
	tr := s.Tree
	links := nodeAt(t, tr, "links")
	before := links.Alloc()
	var carriers []*Node
	linked := 0
	var walk func(n *Node)
	walk = func(n *Node) {
		for _, c := range n.children {
			switch {
			case c.IsDir():
				walk(c)
			case c.has(flagLinked):
				linked++
				if c.Alloc() != 0 {
					t.Errorf("%s: further link allocates %d", c.Name, c.Alloc())
				}
			case c.Alloc() > 0:
				carriers = append(carriers, c)
			}
		}
	}
	walk(links)
	if len(carriers) != 2 || linked != 122 {
		t.Fatalf("%d carriers, %d further links; want 2 and 122", len(carriers), linked)
	}
	for _, c := range carriers {
		if err := s.Remove(c.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := links.Alloc(); got != before {
		t.Errorf("links alloc %d after removing the carriers, want %d", got, before)
	}
	if got := s.Progress().Alloc; got != tr.Root.Alloc() {
		t.Errorf("progress alloc %d, root %d", got, tr.Root.Alloc())
	}
	checkTotals(t, tr.Root)
}

// Writing out the volume's cache before the MFT is read can take long: it
// runs on the scan's goroutine, so Start returns at once and Cancel works
// meanwhile.
func TestMFTFlushInBackground(t *testing.T) {
	release := make(chan struct{})
	flushing := make(chan struct{})
	old, oldRoot := openMFTHook, autoMFTRoot
	openMFTHook = func(string) (*mftSource, error) {
		return &mftSource{
			r: bytes.NewReader(mftImage(t, "c4k")), close: func() {}, device: "image",
			flush: func() { close(flushing); <-release },
		}, nil
	}
	autoMFTRoot = func(string) bool { return true }
	t.Cleanup(func() { openMFTHook, autoMFTRoot = old, oldRoot })
	started := make(chan *Scan)
	go func() {
		s, err := Start(t.TempDir(), 1, Options{})
		if err != nil {
			t.Error(err)
		}
		started <- s
	}()
	var s *Scan
	select {
	case s = <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("Start waits for the flush")
	}
	<-flushing
	s.Cancel()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Cancel waits for the flush")
	}
	close(release)
	<-s.Idle()
	if p := s.Progress(); !p.Cancelled {
		t.Errorf("after cancel: %+v", p)
	}
}
