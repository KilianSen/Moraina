package diskmap

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"diskvis/internal/ntfs"
)

// The MFT path is tested on the NTFS images of internal/ntfs (made with
// ntfs-3g, see its testdata/populate.sh), standing in for a raw volume,
// with a scan tree built from the same image the way the MFT scan builds
// one: every name a node, hard links counted once.

var (
	imageMu    sync.Mutex
	imageCache = map[string][]byte{}
)

func ntfsImage(t *testing.T, name string) []byte {
	t.Helper()
	imageMu.Lock()
	defer imageMu.Unlock()
	if b, ok := imageCache[name]; ok {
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
	imageCache[name] = b
	return b
}

// fakeNode is a node of the test scan tree.
type fakeNode struct {
	parent uint32
	name   string
	rec    uint32
	path   string // below the volume root, with /
}

// fakeScan is a scan tree of an image.
type fakeScan struct {
	nodes []fakeNode // by ID; 0 is the root
	files []File
	geo   geometry
	tab   *ntfs.Table
	img   []byte
}

func (s *fakeScan) parent(id uint32) (uint32, string, bool) {
	if id == 0 || int(id) >= len(s.nodes) {
		return 0, "", false
	}
	return s.nodes[id].parent, s.nodes[id].name, true
}

func (s *fakeScan) byPath(path string) uint32 {
	for id, n := range s.nodes {
		if n.path == path {
			return uint32(id)
		}
	}
	return NoNode
}

// newFakeScan reads the image and builds a scan tree of it from the
// record of the folder at below (path components below the volume root),
// listing the files the way Tree.MapFiles does: no links or empty files,
// further hard links with nothing allocated.
func newFakeScan(t *testing.T, name string, below ...string) *fakeScan {
	t.Helper()
	img := ntfsImage(t, name)
	v, err := ntfs.Open(bytes.NewReader(img))
	if err != nil {
		t.Fatal(err)
	}
	tab, err := v.ReadTable(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	dirs := tab.Dirs()
	s := &fakeScan{tab: tab, img: img}
	s.geo = geometry{root: string(filepath.Separator), fs: "NTFS", total: int64(len(img)), clusterSize: int64(v.ClusterSize)}
	root := uint32(ntfs.RootRecord)
	for _, b := range below {
		rec, ok := dirs.LookupFold(root, b)
		if !ok {
			t.Fatalf("%s: no folder %s", name, b)
		}
		root = rec
	}
	s.nodes = []fakeNode{{rec: root, path: strings.Join(below, "/")}}
	counted := map[uint32]bool{}
	var visit func(id uint32, depth int)
	visit = func(id uint32, depth int) {
		dir := s.nodes[id]
		type kid struct {
			name string
			rec  uint32
		}
		var kids []kid
		dirs.Each(dir.rec, func(name string, rec uint32) { kids = append(kids, kid{name, rec}) })
		slices.SortFunc(kids, func(a, b kid) int { return cmp.Compare(a.name, b.name) })
		for _, k := range kids {
			nid := uint32(len(s.nodes))
			p := k.name
			if dir.path != "" {
				p = dir.path + "/" + k.name
			}
			s.nodes = append(s.nodes, fakeNode{parent: id, name: k.name, rec: k.rec, path: p})
			f := &tab.Files[k.rec]
			switch {
			case f.IsLink():
			case f.IsDir():
				if depth < 100 {
					visit(nid, depth+1)
				}
			default:
				alloc := f.Total
				if f.Resident() {
					alloc = (f.Size + 7) &^ 7
				}
				if counted[k.rec] {
					alloc = 0
				}
				counted[k.rec] = true
				if alloc == 0 && f.Size == 0 {
					continue
				}
				meta := k.rec < ntfs.FirstUserRecord || strings.HasPrefix(p, "$Extend/")
				s.files = append(s.files, File{ID: nid, Name: k.name, Alloc: alloc, Meta: meta})
			}
		}
	}
	visit(0, 0)
	return s
}

// input returns the Input of the scan, reading the image as the volume.
func (s *fakeScan) input(t *testing.T) Input {
	t.Helper()
	old := openVolumeHook
	t.Cleanup(func() { openVolumeHook = old })
	openVolumeHook = func(context.Context, geometry) (io.ReaderAt, func(), error) {
		return bytes.NewReader(s.img), func() {}, nil
	}
	root := s.geo.root
	if p := s.nodes[0].path; p != "" {
		root = filepath.Join(root, filepath.FromSlash(p))
	}
	return Input{
		Root: root, Files: s.files, Parent: s.parent, RootID: 0,
		PathOf: func(id uint32) string { return s.nodes[id].path },
	}
}

// mapOf runs the MFT path and builds the map, as Analyze does.
func (s *fakeScan) mapOf(t *testing.T, in Input) (*Map, []File, []readResult) {
	t.Helper()
	extra, results, err := readMFT(context.Background(), in.Files, s.geo, in, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	files := append(slices.Clip(in.Files), extra...)
	if len(results) != len(files) {
		t.Fatalf("%d results for %d files", len(results), len(files))
	}
	recs, extents, aliases, sum := summarize(files, results)
	m := build(s.geo, nil, recs, extents, aliases)
	m.summary = sum
	m.pathOf = in.PathOf
	return m, files, results
}

func TestMFTExtents(t *testing.T) {
	for _, name := range []string{"c4k", "c512", "c64k"} {
		t.Run(name, func(t *testing.T) {
			s := newFakeScan(t, name)
			m, files, results := s.mapOf(t, s.input(t))
			cs := s.geo.clusterSize
			metas := map[string]bool{}
			for i, f := range files {
				r := results[i]
				if !r.read {
					t.Errorf("%s: not found in the MFT", s.nodes[f.ID].path)
					continue
				}
				if f.ID == NoNode {
					metas[f.Path] = true
					if !f.Meta || r.err != nil {
						t.Errorf("metafile %s: meta %v, %v", f.Path, f.Meta, r.err)
					}
					continue
				}
				n := s.nodes[f.ID]
				tf := &s.tab.Files[n.rec]
				var mapped int64
				for _, e := range r.ext {
					mapped += e.Length
					if e.Offset%cs != 0 || e.Length%cs != 0 {
						t.Errorf("%s: extent %+v not in clusters", n.path, e)
					}
				}
				switch {
				case f.Meta:
					// All streams: at least the unnamed one.
					if !tf.Resident() && mapped < tf.Total {
						t.Errorf("%s: %d bytes mapped, %d allocated", n.path, mapped, tf.Total)
					}
				case tf.Resident() || tf.Total == 0:
					if !errors.Is(r.err, errNoExtents) {
						t.Errorf("%s: resident, got %v %v", n.path, r.ext, r.err)
					}
				case mapped != tf.Total:
					t.Errorf("%s: %d bytes mapped, %d allocated (%v)", n.path, mapped, tf.Total, r.err)
				}
			}
			// The scan lists the metafiles; $Secure, whose space is all in
			// its named stream $SDS, it lists as empty.
			if !metas[s.geo.root+"$Secure"] || len(metas) != 1 {
				t.Errorf("metafiles added: %v, want $Secure", metas)
			}
			for _, p := range []string{"$MFT", "$LogFile", "$Bitmap"} {
				if !m.Mapped(s.byPath(p)) {
					t.Errorf("%s: not mapped", p)
				}
			}

			// No byte of the volume mapped twice.
			byPos := slices.Clone(m.byPos)
			for i := 1; i < len(byPos); i++ {
				a, b := m.extents[byPos[i-1]], m.extents[byPos[i]]
				if a.Offset+a.Length > b.Offset {
					t.Errorf("%s and %s overlap: %+v %+v", m.frags(m.owner[byPos[i-1]]).Path, m.frags(m.owner[byPos[i]]).Path, a, b)
				}
			}

			// Hard links: one file mapped, every link highlights it.
			ids := []uint32{s.byPath("links/a/data.bin"), s.byPath("links/a/data-again.bin"), s.byPath("links/b/data.bin")}
			want := m.Highlight(ids[:1], 1000)
			if !slices.Contains(want, 1) {
				t.Fatal("links/a/data.bin: not highlighted")
			}
			for _, id := range ids {
				if !m.Mapped(id) || !slices.Equal(m.Highlight([]uint32{id}, 1000), want) {
					t.Errorf("%s: mapped %v, highlight differs", s.nodes[id].path, m.Mapped(id))
				}
			}
			mapped := 0
			for _, id := range ids {
				for _, ref := range m.filesOf(id) {
					if m.files[ref.fi].id == id {
						mapped++
					}
				}
			}
			if mapped != 1 {
				t.Errorf("hard links mapped %d times, want once", mapped)
			}
			many := 0
			for id, n := range s.nodes {
				if strings.HasPrefix(n.path, "links/many/") && m.Mapped(uint32(id)) {
					many++
				}
			}
			if many != 121 {
				t.Errorf("links/many: %d of 121 links mapped", many)
			}

			sum := m.Summary()
			t.Logf("%d files mapped, %d fragmented, %d resident, %d unreadable, %d metafiles added",
				sum.Files, sum.Fragmented, sum.Resident, sum.Unreadable, len(metas))
			if sum.Unreadable != 0 {
				t.Errorf("%d unreadable", sum.Unreadable)
			}
			if name == "c4k" {
				ff := m.MostFragmented(10, nil)
				i := slices.IndexFunc(ff, func(f FileFrags) bool { return f.Path == "frag/a.bin" })
				if i < 0 || ff[i].Fragments < 100 {
					t.Errorf("most fragmented: %+v", ff)
				}
			}
		})
	}
}

// TestMFTMetafilesHidden: a scan that does not list the metafiles (the
// folder lister) gets them added, as metadata without a node.
func TestMFTMetafilesHidden(t *testing.T) {
	s := newFakeScan(t, "c4k")
	in := s.input(t)
	in.Files = slices.DeleteFunc(slices.Clone(in.Files), func(f File) bool { return f.Meta })
	m, files, _ := s.mapOf(t, in)
	added := map[string]bool{}
	for _, f := range files {
		if f.ID == NoNode {
			added[strings.TrimPrefix(f.Path, s.geo.root)] = f.Meta
		}
	}
	for _, name := range []string{"$MFT", "$MFTMirr", "$LogFile", "$Bitmap", "$Boot", "$UpCase", "$Secure"} {
		if !added[name] {
			t.Errorf("%s not added as metadata (%v)", name, added)
		}
	}
	var meta int64
	for _, b := range m.meta {
		meta += b
	}
	if meta == 0 {
		t.Error("no metadata on the map")
	}
}

// TestMFTSubfolder maps a scan of one folder, its path typed in another
// case.
func TestMFTSubfolder(t *testing.T) {
	s := newFakeScan(t, "c4k", "links")
	in := s.input(t)
	in.Root = filepath.Join(s.geo.root, "LINKS")
	m, files, results := s.mapOf(t, in)
	for i, f := range files {
		if f.ID != NoNode && !results[i].read {
			t.Errorf("%s: not found", s.nodes[f.ID].path)
		}
	}
	if id := s.byPath("links/b/data.bin"); !m.Mapped(id) {
		t.Error("links/b/data.bin: not mapped")
	}
}

// TestMFTNotFound: files the MFT does not have (created since the scan)
// are left for the per-file path, the others still found.
func TestMFTNotFound(t *testing.T) {
	s := newFakeScan(t, "c4k")
	in := s.input(t)
	names := s.byPath("names")
	s.nodes = append(s.nodes,
		fakeNode{parent: names, name: "new since the scan.txt"},
		fakeNode{parent: names, name: "new folder"},
	)
	newFile := uint32(len(s.nodes) - 2)
	s.nodes = append(s.nodes, fakeNode{parent: uint32(len(s.nodes) - 1), name: "inner.txt"})
	inNewFolder := uint32(len(s.nodes) - 1)
	upper := s.byPath("names/CASE.txt")
	// A name in another case is another file in a case-sensitive folder.
	s.nodes = append(s.nodes, fakeNode{parent: names, name: "case.txt"})
	otherCase := uint32(len(s.nodes) - 1)
	in.Files = append(slices.Clip(in.Files),
		File{ID: newFile, Name: "new since the scan.txt", Alloc: 4096},
		File{ID: inNewFolder, Name: "inner.txt", Alloc: 4096},
		File{ID: otherCase, Name: "case.txt", Alloc: 4096},
		File{ID: NoNode, Name: "x", Path: "x"},
	)
	_, files, results := s.mapOf(t, in)
	for i, f := range files {
		switch f.ID {
		case newFile, inNewFolder, otherCase:
			if results[i].read {
				t.Errorf("%s: found", f.Name)
			}
		case upper:
			if !results[i].read {
				t.Error("CASE.txt: not found")
			}
		}
		if f.Path == "x" && results[i].read {
			t.Error("a file without a node was found")
		}
	}
}

// TestMFTUnusable: whatever keeps the MFT from being used is an error, so
// that Analyze asks file by file.
func TestMFTUnusable(t *testing.T) {
	s := newFakeScan(t, "c4k")
	ctx := context.Background()
	none := func(Progress) {}
	in := s.input(t)

	noTree := in
	noTree.Parent = nil
	if _, _, err := readMFT(ctx, in.Files, s.geo, noTree, none); !errors.Is(err, errNoMFT) {
		t.Errorf("no tree: %v", err)
	}
	fat := s.geo
	fat.fs = "FAT32"
	if _, _, err := readMFT(ctx, in.Files, fat, in, none); !errors.Is(err, errNoMFT) {
		t.Errorf("FAT32: %v", err)
	}
	badRoot := in
	badRoot.Root = filepath.Join(s.geo.root, "no such folder")
	if _, _, err := readMFT(ctx, in.Files, s.geo, badRoot, none); err == nil {
		t.Error("a scan root not in the MFT: no error")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := readMFT(cancelled, in.Files, s.geo, in, none); err == nil {
		t.Error("cancelled: no error")
	}
	otherCluster := s.geo
	otherCluster.clusterSize *= 2
	if _, _, err := readMFT(ctx, in.Files, otherCluster, in, none); err == nil {
		t.Error("cluster size mismatch: no error")
	}
	openVolumeHook = func(context.Context, geometry) (io.ReaderAt, func(), error) { return nil, nil, os.ErrPermission }
	if _, _, err := readMFT(ctx, in.Files, s.geo, in, none); !errors.Is(err, errNoMFT) {
		t.Errorf("not administrator: %v", err)
	}
	openVolumeHook = func(context.Context, geometry) (io.ReaderAt, func(), error) {
		return bytes.NewReader(make([]byte, 1<<20)), func() {}, nil
	}
	if _, _, err := readMFT(ctx, in.Files, s.geo, in, none); err == nil {
		t.Error("not NTFS: no error")
	}
}

// TestHardLinksPerFile: read file by file, further hard links (nothing
// allocated, the same extents) become aliases of the file the scan
// counted, even when they come first.
func TestHardLinksPerFile(t *testing.T) {
	files := []File{
		{ID: 1, Alloc: 0},   // a link listed before the counted file
		{ID: 2, Alloc: 100}, // the counted one
		{ID: 3, Alloc: 0},   // another link
		{ID: 4, Alloc: 0},   // a lone link: its other names are outside the scan
		{ID: 5, Alloc: 50},
		{ID: 6, Alloc: 0}, // shared extent (reflink): not a hard link
		{ID: 7, Alloc: 50},
	}
	ext := func(off int64, shared bool) readResult {
		return readResult{ext: []Extent{{Offset: off, Length: 100, Shared: shared}}, read: true}
	}
	results := []readResult{ext(0, false), ext(0, false), ext(0, false), ext(500, false), ext(800, false), ext(900, true), ext(900, true)}
	recs, extents, aliases, sum := summarize(files, results)
	if sum.Files != 5 || len(extents) != 5 {
		t.Errorf("%d files, %d extents; want 5 (2 4 5 6 7)", sum.Files, len(extents))
	}
	m := build(geometry{total: 1000, clusterSize: 10}, nil, recs, extents, aliases)
	for id := uint32(1); id <= 7; id++ {
		if !m.Mapped(id) {
			t.Errorf("%d not mapped", id)
		}
	}
	if got := m.filesOf(1); len(got) != 1 || m.files[got[0].fi].id != 2 {
		t.Errorf("1 is not an alias of 2: %+v", got)
	}
	if !slices.Equal(m.Highlight([]uint32{3}, 10), m.Highlight([]uint32{2}, 10)) {
		t.Error("a link highlights differently")
	}
}

// TestMFTBadRunsRetried: a file whose runs cannot be used (here: past the
// end of the volume) is left unread, for the per-file path to ask, not
// counted unreadable.
func TestMFTBadRunsRetried(t *testing.T) {
	s := newFakeScan(t, "c4k")
	v, err := ntfs.Open(bytes.NewReader(s.img))
	if err != nil {
		t.Fatal(err)
	}
	tab, err := v.ReadTableRuns(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	dirs := tab.Dirs()
	recs, err := matchFiles(context.Background(), tab, dirs, s.files, s.input(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, ok := mftExtents(tab, dirs, s.files, recs, s.geo)
	small := s.geo
	small.total = s.geo.clusterSize // every extent lies past it
	_, results := mftExtents(tab, dirs, s.files, recs, small)
	withExtents := 0
	for i, f := range s.files {
		if len(ok[i].ext) == 0 {
			continue
		}
		withExtents++
		if r := results[i]; r.read || r.err != nil {
			t.Errorf("%s: read %v, %v; want unread for the per-file path", s.nodes[f.ID].path, r.read, r.err)
		}
	}
	if withExtents == 0 {
		t.Fatal("no file with extents in the image")
	}
}

// TestMFTVolumeSizeFromBoot: the extents are checked against the size the
// boot sector gives, not the one a disk quota leaves the user.
func TestMFTVolumeSizeFromBoot(t *testing.T) {
	s := newFakeScan(t, "c4k")
	in := s.input(t)
	quota := s.geo
	quota.total = s.geo.clusterSize
	_, results, err := readMFT(context.Background(), in.Files, quota, in, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	_, want, err := readMFT(context.Background(), in.Files, s.geo, in, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range in.Files {
		if r := results[i]; len(r.ext) != len(want[i].ext) || r.read != want[i].read {
			t.Errorf("%s: %d extents (read %v), want %d", s.nodes[f.ID].path, len(r.ext), r.read, len(want[i].ext))
		}
	}
}
