package scan

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestFiletimeToUnix(t *testing.T) {
	for _, c := range []struct{ ft, want int64 }{
		{0, 0},
		{filetimeUnixEpoch, 0},
		{filetimeUnixEpoch + 15*filetimePerSecond + 5, 15},
		{filetimeUnixEpoch - 5, -1}, // just before 1970 rounds down
		{filetimeUnixEpoch - 2*filetimePerSecond, -2},
	} {
		if got := filetimeToUnix(c.ft); got != c.want {
			t.Errorf("filetimeToUnix(%d) = %d, want %d", c.ft, got, c.want)
		}
	}
}

func TestLongPath(t *testing.T) {
	for in, want := range map[string]string{
		`C:\x`:            `\\?\C:\x`,
		`\\srv\share\x`:   `\\?\UNC\srv\share\x`,
		`\\?\C:\x`:        `\\?\C:\x`,
		`\\.\C:\x`:        `\\.\C:\x`,
		`\\?\UNC\srv\s\x`: `\\?\UNC\srv\s\x`,
	} {
		if got := longPath(in); got != want {
			t.Errorf("longPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// dirRecord encodes one FILE_FULL_DIR_INFO record.
func dirRecord(name string, next uint32, size int64) []byte {
	n := utf16.Encode([]rune(name))
	b := make([]byte, 68+2*len(n))
	le := binary.LittleEndian
	le.PutUint32(b[0:], next)
	le.PutUint64(b[40:], uint64(size))
	le.PutUint64(b[48:], uint64(size))
	le.PutUint32(b[60:], uint32(2*len(n)))
	for i, c := range n {
		le.PutUint16(b[68+2*i:], c)
	}
	return b
}

func TestParseDirInfo(t *testing.T) {
	first := dirRecord("a.txt", 0, 10)
	pad := (len(first) + 7) &^ 7
	binary.LittleEndian.PutUint32(first[0:], uint32(pad))
	buf := append(append(first, make([]byte, pad-len(first))...), dirRecord("b", 0, 20)...)
	out, err := parseDirInfo(nil, buf, classFull, `C:\x`)
	if err != nil || len(out) != 2 || out[0].name != "a.txt" || out[1].name != "b" || out[1].size != 20 {
		t.Fatalf("parsed %+v, %v", out, err)
	}

	for name, bad := range map[string][]byte{
		"name past the end": dirRecord("a", 0, 1)[:69],
		"next past the end": dirRecord("abc", 4096, 1),
		"next inside entry": dirRecord("abc", 8, 1),
		"odd name length": func() []byte {
			b := dirRecord("ab", 0, 1)
			binary.LittleEndian.PutUint32(b[60:], 3)
			return b
		}(),
		"short header": make([]byte, 20),
		"odd next": func() []byte {
			b := append(dirRecord("a", 75, 1), make([]byte, 7)...)
			return append(b, dirRecord("b", 0, 1)...)
		}(),
	} {
		if _, err := parseDirInfo(nil, bad, classFull, `C:\x`); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestOnVolume(t *testing.T) {
	for _, c := range []struct {
		vol, path string
		want      bool
	}{
		{`C:\`, `C:\`, true},
		{`C:\`, `c:\x\y`, true},
		{`C:\Mount\Vol\`, `C:\Mount\Vol`, true}, // the root of a volume mounted in a folder
		{`C:\Mount\Vol\`, `c:\mount\vol\x`, true},
		{`C:\Mount\Vol\`, `C:\Mount\Volume2`, false},
		{`C:\Mount\Vol\`, `C:\Mount`, false},
		{`D:\`, `C:\x`, false},
		{``, `C:\x`, false},
	} {
		if got := (&volInfo{volRoot: c.vol}).onVolume(c.path); got != c.want {
			t.Errorf("volume %q: onVolume(%q) = %v, want %v", c.vol, c.path, got, c.want)
		}
	}
}

func TestHardLinksCountedOnce(t *testing.T) {
	root := t.TempDir()
	if v := newVolInfo(root); !v.dedupe {
		t.Skip("not on NTFS")
	}
	write(t, filepath.Join(root, "a", "data.bin"), 100_000)
	if err := os.Link(filepath.Join(root, "a", "data.bin"), filepath.Join(root, "link.bin")); err != nil {
		t.Skipf("cannot create a hard link: %v", err)
	}
	s, err := Start(root, 1, Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	p := s.Progress()
	if p.Files != 2 || p.Bytes != 200_000 || p.Alloc >= 200_000 || p.Alloc < 100_000 {
		t.Fatalf("progress = %+v, want 2 files, 200000 bytes, allocated once", p)
	}
}

func TestLinkNameEndingInDot(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "real")
	write(t, filepath.Join(target, "f.bin"), 10)
	link := filepath.Join(root, "link.")
	if err := os.Symlink(target, longPath(link)); err != nil {
		// Without developer mode only a junction can be made. mklink drops
		// the trailing dot; a rename with the \\?\ prefix keeps it.
		tmp := filepath.Join(root, "tmp")
		if exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", tmp, target).Run() != nil {
			t.Skipf("cannot create a link: %v", err)
		}
		if err := os.Rename(longPath(tmp), longPath(link)); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Start(root, 1, Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	for _, r := range s.Tree.Rows(map[uint32]bool{0: true}, ModeSize, 10) {
		if r.Name == "link." {
			if r.LinkTarget != target {
				t.Fatalf("target = %q, want %q", r.LinkTarget, target)
			}
			return
		}
	}
	t.Fatal("no row for the link")
}

// TestCompressedAllocation: the listing's allocation of NTFS-compressed and
// sparse files is what they really take; WOF-compressed files, which list
// as allocating nothing, are asked.
func TestCompressedAllocation(t *testing.T) {
	root := t.TempDir()
	if v := newVolInfo(root); !v.dedupe {
		t.Skip("not on NTFS")
	}
	run := func(args ...string) bool {
		return exec.CommandContext(t.Context(), args[0], args[1:]...).Run() == nil
	}
	data := make([]byte, 2_000_000)
	for i := range data {
		data[i] = "wofdata\n"[i%8]
	}
	for name, b := range map[string][]byte{"ntfs.bin": data, "wof.bin": data, "sparse.bin": nil} {
		if err := os.WriteFile(filepath.Join(root, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !run("compact", "/c", filepath.Join(root, "ntfs.bin")) || !run("compact", "/c", "/exe:xpress4k", filepath.Join(root, "wof.bin")) {
		t.Skip("compact failed")
	}
	sparse := filepath.Join(root, "sparse.bin")
	if !run("fsutil", "sparse", "setflag", sparse) || !run("fsutil", "file", "seteof", sparse, "10000000") {
		t.Skip("fsutil failed")
	}
	out, err := listDir(root, newVolInfo(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range out {
		want := compressedSize(filepath.Join(root, e.name), -1)
		if e.alloc != want || e.size == 0 {
			t.Errorf("%s: size %d alloc %d, Windows says %d", e.name, e.size, e.alloc, want)
		}
		if e.name != "sparse.bin" && e.alloc >= e.size {
			t.Errorf("%s: alloc %d not compressed", e.name, e.alloc)
		}
	}
}

// TestFinalPath: a scan root that is a junction is resolved to its target,
// whose volume is the one read and deduplicated.
func TestFinalPath(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.MkdirAll(filepath.Join(target, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	j := filepath.Join(root, "j")
	if exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", j, target).Run() != nil {
		t.Skip("cannot create a junction")
	}
	want, err := filepath.EvalSymlinks(filepath.Join(target, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	if got := localFinalPath(filepath.Join(j, "sub")); !strings.EqualFold(got, want) {
		t.Errorf("localFinalPath = %q, want %q", got, want)
	}
	if got := localFinalPath(filepath.Join(root, "missing")); got != filepath.Join(root, "missing") {
		t.Errorf("a path that cannot be resolved changed to %q", got)
	}
}

// linkPair makes x/a and y/b, two hard links of one file of size bytes.
func linkPair(t *testing.T, root string, size int) (a, b string) {
	t.Helper()
	if v := newVolInfo(root); !v.dedupe {
		t.Skip("not on NTFS")
	}
	a, b = filepath.Join(root, "x", "a"), filepath.Join(root, "y", "b")
	write(t, a, size)
	if err := os.MkdirAll(filepath.Dir(b), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(a, b); err != nil {
		t.Skipf("cannot create a hard link: %v", err)
	}
	return a, b
}

func appendTo(t *testing.T, path string, n int) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(make([]byte, n)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestStaleLinkSizes: NTFS updates only the directory entry of the link a
// file was written through; the scan asks the file about the other links,
// so the data is counted with its real allocation whichever link is
// listed first.
func TestStaleLinkSizes(t *testing.T) {
	for range 3 {
		root := t.TempDir()
		a, _ := linkPair(t, root, 10)
		appendTo(t, a, 3_000_000)
		p := scanDone(t, root, Options{Workers: 4}).Progress()
		if p.Files != 2 || p.Alloc < 3_000_010 || p.Alloc > 3_100_000 {
			t.Fatalf("progress = %+v, want 2 files allocating 3 MB once", p)
		}
	}
}

// TestExcludedLinkKeepsAllocation: a file whose other link is excluded is
// still counted with its allocation.
func TestExcludedLinkKeepsAllocation(t *testing.T) {
	for _, name := range []string{"a", "b"} {
		for _, workers := range []int{1, 4} {
			root := t.TempDir()
			linkPair(t, root, 100_000)
			p := scanDone(t, root, Options{Workers: workers, Exclude: NewExcluder([]string{name})}).Progress()
			if p.Files != 1 || p.Alloc < 100_000 {
				t.Fatalf("%s excluded, workers %d: progress = %+v, want 1 file allocating 100 kB", name, workers, p)
			}
		}
	}
}

// TestRefreshChangedLink: a hard link counted without allocation (its data
// counted on the other link) keeps none when it changes. Each link is
// written through in turn: one of them is the one counted without.
func TestRefreshChangedLink(t *testing.T) {
	for _, through := range []int{0, 1} {
		root := t.TempDir()
		a, b := linkPair(t, root, 200_000)
		s := scanDone(t, root, Options{Workers: 4})
		before := s.Tree.Root.Alloc()
		path := []string{a, b}[through]
		appendTo(t, path, 100)
		if _, err := s.Refresh([]Dirty{{Path: filepath.Dir(path)}}); err != nil {
			t.Fatal(err)
		}
		if got := s.Tree.Root.Alloc(); got != before {
			t.Fatalf("alloc %d after appending 100 bytes through %s, was %d", got, path, before)
		}
	}
}
