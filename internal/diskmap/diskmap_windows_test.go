package diskmap

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestCountBits(t *testing.T) {
	b := []byte{0xFF, 0x0F, 0x00, 0x80, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x01}
	slow := func(from, to uint64) uint64 {
		var c uint64
		for i := from; i < to; i++ {
			c += uint64(b[i/8] >> (i % 8) & 1)
		}
		return c
	}
	for from := range uint64(len(b) * 8) {
		for to := from; to <= uint64(len(b)*8); to++ {
			if got, want := countBits(b, from, to), slow(from, to); got != want {
				t.Fatalf("[%d,%d): %d, want %d", from, to, got, want)
			}
		}
	}
}

func TestCountUsed(t *testing.T) {
	bm := &bitmap{bucket: 3 * 4096, used: make([]int64, 4), total: 12 * 4096}
	// clusters 0-11 in buckets of 3; bits: 1111 0000 1010
	countUsed(bm, []byte{0x0F, 0x05}, 0, 12, 3, 4096)
	want := []int64{3 * 4096, 1 * 4096, 1 * 4096, 1 * 4096}
	for i := range want {
		if bm.used[i] != want[i] {
			t.Errorf("bucket %d: %d, want %d", i, bm.used[i], want[i])
		}
	}
}

// TestAnalyzeTempDir maps a few files written for the test. Files of a
// few hundred bytes stay resident in the MFT and have no extents.
func TestAnalyzeTempDir(t *testing.T) {
	dir := t.TempDir()
	files := make([]File, 0, 4)
	for i, size := range []int{100, 64 << 10, 1 << 20} {
		p := filepath.Join(dir, string(rune('a'+i)))
		if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, File{ID: uint32(i + 1), Path: p})
	}
	files = append(files, File{ID: 9, Path: filepath.Join(dir, "missing")})
	m, err := Analyze(context.Background(), Input{Root: dir, Files: files})
	if errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	s := m.Summary()
	t.Logf("%+v", s)
	if s.Unreadable != 1 {
		t.Errorf("unreadable %d, want 1 (the missing file)", s.Unreadable)
	}
	if !m.Mapped(2) || !m.Mapped(3) {
		t.Errorf("the 64 KiB and 1 MiB files were not mapped")
	}
	if s.Total <= 0 || s.ClusterSize <= 0 || s.Root == "" {
		t.Errorf("geometry: %+v", s)
	}
	if s.HasBitmap && s.Used <= 0 {
		t.Errorf("bitmap without used space")
	}
	cells := m.Cells(4096)
	hl := m.Highlight([]uint32{3}, 4096)
	found := false
	for i := range hl {
		if hl[i] == 1 {
			found = true
			if c := Class(cells[i]); c != ClassFile && c != ClassFragmented && c != ClassMeta {
				t.Errorf("highlighted cell %d has class %d", i, c)
			}
		}
	}
	if !found {
		t.Error("no cell highlighted for the 1 MiB file")
	}
}

func TestAnalyzeCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m, err := Analyze(ctx, Input{Root: t.TempDir(), Files: []File{{ID: 1, Path: "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	if s := m.Summary(); !s.Cancelled || s.Unreadable != 0 || s.Resident != 0 {
		t.Errorf("%+v", s)
	}
}

// TestAnalyzeWOF maps a file compressed by the Windows Overlay Filter
// (compact /exe, as CompactOS does): its unnamed stream is sparse and
// empty, the data is in the WofCompressedData stream. It must be mapped
// from there, not counted as a small file resident in the MFT.
func TestAnalyzeWOF(t *testing.T) {
	compact, err := exec.LookPath("compact.exe")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "wof.bin")
	// Compressible, and far too big to be resident.
	data := []byte(strings.Repeat("DiskVis maps where files lie on the disk. ", 1<<14))
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), compact, "/c", "/exe:xpress4k", p).CombinedOutput()
	if err != nil {
		t.Skipf("compact /exe: %v\n%s", err, out)
	}
	if ext, err := os.Stat(p + ":WofCompressedData"); err != nil || ext.Size() == 0 {
		t.Skipf("compact did not compress the file through WOF (%v)\n%s", err, out)
	}
	m, err := Analyze(context.Background(), Input{Root: dir, Files: []File{{ID: 1, Path: p}}})
	if errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	s := m.Summary()
	t.Logf("%+v", s)
	// The summary counts the MFT too when it can be opened (elevated), so
	// the file's own bytes are looked at.
	var mapped int64
	for _, ref := range m.filesOf(1) {
		mapped += m.files[ref.fi].bytes
	}
	if s.Resident != 0 || !m.Mapped(1) || mapped == 0 {
		t.Errorf("the WOF file was not mapped (resident %d, mapped %v, bytes %d)", s.Resident, m.Mapped(1), mapped)
	}
	if mapped >= int64(len(data)) {
		t.Errorf("mapped %d bytes, want the compressed size, below %d", mapped, len(data))
	}
}

// TestVolumeSize: the volume's size as FileFsFullSizeInformationEx gives
// it, whole clusters, at least what GetDiskFreeSpaceEx leaves the user
// (less under a disk quota).
func TestVolumeSize(t *testing.T) {
	geo, err := volumeGeometry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	actual := actualVolumeSize(geo.root)
	if actual <= 0 {
		t.Skip("FileFsFullSizeInformationEx not answered (Windows before 10 1809?)")
	}
	if geo.total != actual || actual%geo.clusterSize != 0 {
		t.Errorf("total %d, actual %d, cluster %d", geo.total, actual, geo.clusterSize)
	}
	root, err := windows.UTF16PtrFromString(geo.root)
	if err != nil {
		t.Fatal(err)
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(root, &free, &total, &totalFree); err != nil {
		t.Fatal(err)
	}
	if uint64(actual) < total {
		t.Errorf("actual size %d below the user's total %d", actual, total)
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

// TestExtentsLongPath asks where a file is whose path is longer than
// MAX_PATH: without the \\?\ prefix it would be "unreadable".
func TestExtentsLongPath(t *testing.T) {
	dir := t.TempDir()
	deep := dir
	for len(deep) < 300 {
		deep = filepath.Join(deep, strings.Repeat("d", 40))
	}
	if err := os.MkdirAll(deep, 0o750); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(deep, "file")
	if err := os.WriteFile(p, make([]byte, 64<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	geo, err := volumeGeometry(dir)
	if err != nil {
		t.Skip(err)
	}
	ext, err := fileExtents(p, geo)
	if errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil || len(ext) == 0 {
		t.Fatalf("%d-character path: %v, %d extents", len(p), err, len(ext))
	}
	// A name ending in a dot, which Win32 trims without the prefix
	// (opening "file." would open "file"); this fails without \?\ even
	// where LongPathsEnabled is set.
	dot := filepath.Join(dir, "dotted.")
	if err := os.WriteFile(`\\?\`+dot, make([]byte, 64<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	if ext, err := fileExtents(dot, geo); err != nil || len(ext) == 0 {
		t.Errorf("name ending in a dot: %v, %d extents", err, len(ext))
	}
	_ = os.Remove(`\\?\` + dot)
}

// TestWaitFlush: a flush that does not end does not hold up the map past
// the limit, nor a cancelled one at all.
func TestWaitFlush(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	if err := waitFlush(context.Background(), 10*time.Millisecond, func() { <-block }); err != nil {
		t.Errorf("timed out flush: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitFlush(ctx, time.Hour, func() { <-block }); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled flush: %v", err)
	}
	ran := false
	if err := waitFlush(context.Background(), time.Hour, func() { ran = true }); err != nil || !ran {
		t.Errorf("flush: %v, ran %v", err, ran)
	}
}

// TestOtherVolume: a file whose volume serial number is not the mapped
// volume's (reached through a junction or followed link) is not mapped.
func TestOtherVolume(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	if err := os.WriteFile(p, make([]byte, 64<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	geo, err := volumeGeometry(dir)
	if err != nil || !geo.volOK {
		t.Skip("no volume serial", err)
	}
	if _, err := fileExtents(p, geo); err != nil {
		t.Fatalf("own volume: %v", err)
	}
	geo.vol++
	if _, err := fileExtents(p, geo); !errors.Is(err, errOtherVolume) {
		t.Errorf("file of another volume: %v", err)
	}
	recs, _, _, sum := summarize([]File{{ID: 1, Path: p}}, []readResult{{err: errOtherVolume, read: true}})
	if len(recs) != 0 || sum.OtherVolume != 1 || sum.Unreadable != 0 {
		t.Errorf("summary %+v", sum)
	}
}
