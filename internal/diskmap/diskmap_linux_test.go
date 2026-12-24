package diskmap

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"diskvis/internal/volumes"

	"golang.org/x/sys/unix"
)

// writeFile writes size bytes to path in chunks of at most chunk bytes,
// syncing after each so the filesystem allocates the blocks (delayed
// allocation would otherwise leave them unplaced, which FIEMAP reports as
// unknown).
func writeFile(t *testing.T, path string, size, chunk int) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	buf := bytes.Repeat([]byte{0xA5}, chunk)
	for done := 0; done < size; done += chunk {
		if _, err := f.Write(buf[:min(chunk, size-done)]); err != nil {
			t.Fatal(err)
		}
		if err := f.Sync(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAnalyzeLinux(t *testing.T) {
	dir := t.TempDir()
	files := []File{
		{ID: 1, Path: filepath.Join(dir, "empty")},
		{ID: 2, Path: filepath.Join(dir, "small")},
		{ID: 3, Path: filepath.Join(dir, "64k")},
		{ID: 4, Path: filepath.Join(dir, "4m")},
		{ID: 5, Path: filepath.Join(dir, "sparse")},
		{ID: 6, Path: filepath.Join(dir, "missing")},
	}
	writeFile(t, files[0].Path, 0, 1)
	writeFile(t, files[1].Path, 100, 100)
	writeFile(t, files[2].Path, 64<<10, 16<<10)
	writeFile(t, files[3].Path, 4<<20, 256<<10)
	// A sparse file: 4 KiB of data, a 8 MiB hole, 4 KiB of data.
	sp, err := os.Create(files[4].Path)
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte{1}, 4096)
	if _, err := sp.WriteAt(data, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.WriteAt(data, 8<<20); err != nil {
		t.Fatal(err)
	}
	if err := sp.Sync(); err != nil {
		t.Fatal(err)
	}
	_ = sp.Close()

	m, err := Analyze(context.Background(), Input{Root: dir, Files: files})
	if errors.Is(err, ErrUnsupported) {
		t.Skipf("the temporary directory's filesystem has no FIEMAP: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	s := m.Summary()
	t.Logf("%+v", s)
	for _, f := range []uint32{3, 4, 5} {
		if !m.Mapped(f) {
			t.Errorf("file %d not mapped", f)
		}
	}
	if m.Mapped(1) || m.Mapped(6) {
		t.Error("the empty or missing file is mapped")
	}
	if s.HasBitmap || s.Used != 0 {
		t.Errorf("bitmap on Linux: %+v", s)
	}
	if s.Unreadable != 1 {
		t.Errorf("unreadable %d, want 1 (the missing file)", s.Unreadable)
	}
	// The empty file has no extents; the 100-byte one may be inline
	// (ext4 inline_data, Btrfs) or in a block.
	if s.Resident < 1 || s.Files+s.Resident+s.Unreadable != len(files) {
		t.Errorf("files %d resident %d unreadable %d of %d", s.Files, s.Resident, s.Unreadable, len(files))
	}
	if s.Root == "" || s.Root == dir {
		t.Logf("root %q: not resolved to a mount point", s.Root)
	}
	if s.Total <= 0 || s.ClusterSize <= 0 {
		t.Errorf("geometry: %+v", s)
	}
	if s.Bytes < 4<<20+64<<10+8<<10 {
		t.Errorf("mapped bytes %d", s.Bytes)
	}
	// Every extent is on the map: FIEMAP gives places on the device, which
	// is larger than statfs says (it leaves out ext4's own blocks).
	for _, e := range m.extents {
		if e.Offset+e.Length > s.Total {
			t.Errorf("extent %+v past the end of the map at %d", e, s.Total)
		}
	}
	for _, f := range m.MostFragmented(10, nil) {
		t.Logf("fragmented: %+v", f)
	}

	n := MaxCells
	cells := m.Cells(n)
	counts := map[Class]int{}
	for _, c := range cells {
		counts[Class(c)]++
	}
	t.Logf("cells: %v", counts)
	if counts[ClassUnknown] == 0 || counts[ClassFree] > 0 || counts[ClassUsed] > 0 {
		t.Errorf("without a bitmap the rest is unknown: %v", counts)
	}
	if counts[ClassFile]+counts[ClassFragmented]+counts[ClassShared] == 0 {
		t.Errorf("no file cells: %v", counts)
	}
	for _, id := range []uint32{3, 4, 5} {
		hl := m.Highlight([]uint32{id}, n)
		marked := 0
		for i, h := range hl {
			if h == 0 {
				continue
			}
			marked++
			if c := Class(cells[i]); c != ClassFile && c != ClassFragmented && c != ClassShared {
				t.Errorf("file %d: cell %d is class %d", id, i, c)
			}
		}
		if marked == 0 {
			t.Errorf("file %d: nothing highlighted", id)
		}
	}
	if hl := m.Highlight([]uint32{6}, n); bytes.IndexByte(hl, 1) >= 0 {
		t.Error("the missing file is highlighted")
	}
}

func TestAnalyzeUnsupported(t *testing.T) {
	var st unix.Statfs_t
	if err := unix.Statfs("/dev/shm", &st); err != nil || fsNames[uint32(st.Type)] != "tmpfs" {
		t.Skip("no tmpfs at /dev/shm")
	}
	dir, err := os.MkdirTemp("/dev/shm", "diskmap")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	p := filepath.Join(dir, "f")
	writeFile(t, p, 8192, 8192)
	_, err = Analyze(context.Background(), Input{Root: dir, Files: []File{{ID: 1, Path: p}}})
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("tmpfs: %v, want ErrUnsupported", err)
	}
	t.Log(err)
}

// TestFileExtentsBatches reads a file of more extents than one FIEMAP call
// returns: the loop must continue after the first batch and stop at the
// end.
func TestFileExtentsBatches(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "holes")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	const pieces = fiemapBatch*2 + 44
	data := bytes.Repeat([]byte{7}, 4096)
	for i := range pieces {
		if _, err := f.WriteAt(data, int64(i)*64<<10); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	geo, err := volumeGeometry(dir)
	if err != nil {
		t.Fatal(err)
	}
	ext, err := fileExtents(p, geo)
	if errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, e := range ext {
		total += e.Length
	}
	// Each piece is its own extent, but a filesystem may round pieces up to
	// a larger block.
	if len(ext) < pieces || total < pieces*4096 {
		t.Errorf("%d extents, %d bytes; want %d pieces of 4096", len(ext), total, pieces)
	}
}

// TestDeviceSize: the map spans the whole block device the filesystem is
// on, not the smaller size statfs gives (ext4 leaves out its own blocks),
// or files at the end of the device would fall off it.
func TestDeviceSize(t *testing.T) {
	dir := t.TempDir()
	dev := deviceSize(dir)
	if dev == 0 {
		t.Skip("the temporary directory is on no block device")
	}
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		t.Fatal(err)
	}
	statfs := int64(st.Blocks) * int64(st.Frsize) //nolint:unconvert // int32 on 386 and arm
	geo, err := volumeGeometry(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("device %d, statfs %d, %s", dev, statfs, geo.fs)
	if geo.total != max(dev, statfs) {
		t.Errorf("total %d, want the device's %d", geo.total, dev)
	}
	if strings.HasPrefix(geo.fs, "ext") && dev <= statfs {
		t.Errorf("ext: device %d not larger than statfs %d", dev, statfs)
	}
}

func TestFSName(t *testing.T) {
	for _, tc := range []struct {
		magic     uint32
		mountType string
		want      string
	}{
		{extMagic, "ext4", "ext4"},
		{extMagic, "ext3", "ext3"},
		{extMagic, "ext2", "ext2"},
		{extMagic, "", "ext2/3/4"},
		{0x9123683E, "btrfs", "Btrfs"},
		{0x58465342, "xfs", "XFS"},
	} {
		if got := fsName(tc.magic, tc.mountType); got != tc.want {
			t.Errorf("%#x %q: %q, want %q", tc.magic, tc.mountType, got, tc.want)
		}
	}
}

// TestOtherFilesystem: a file of the scan on another filesystem (a crossed
// mount, a followed link) is not mapped: its FIEMAP positions are places
// on its own device.
func TestOtherFilesystem(t *testing.T) {
	dir := t.TempDir()
	geo, err := volumeGeometry(dir)
	if err != nil {
		t.Skip(err)
	}
	other, err := os.MkdirTemp("/dev/shm", "diskvis-test-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(other) })
	var a, b unix.Stat_t
	if unix.Stat(dir, &a) != nil || unix.Stat(other, &b) != nil || a.Dev == b.Dev {
		t.Skip("/dev/shm is on the same device as the temp folder")
	}
	p := filepath.Join(other, "f")
	writeFile(t, p, 64<<10, 64<<10)
	if _, err := fileExtents(p, geo); !errors.Is(err, errOtherVolume) {
		t.Errorf("file on %s mapped on %s's volume: %v", other, dir, err)
	}
	own := filepath.Join(dir, "f")
	writeFile(t, own, 64<<10, 64<<10)
	if _, err := fileExtents(own, geo); errors.Is(err, errOtherVolume) {
		t.Errorf("file on the volume itself refused: %v", err)
	}
}

func TestSameSource(t *testing.T) {
	btrfs := func(src string) *volumes.MountInfo { return &volumes.MountInfo{FSType: "btrfs", Source: src} }
	if !sameSource(btrfs("/dev/sda2"), btrfs("/dev/sda2")) {
		t.Error("two subvolumes of one btrfs")
	}
	if sameSource(btrfs("/dev/sda2"), btrfs("/dev/sdb1")) {
		t.Error("two btrfs filesystems")
	}
	if sameSource(&volumes.MountInfo{FSType: "ext4", Source: "/dev/sda2"}, &volumes.MountInfo{FSType: "ext4", Source: "/dev/sda2"}) {
		t.Error("ext4 on another device number is another filesystem")
	}
	if sameSource(nil, btrfs("x")) {
		t.Error("unknown mount")
	}
}
