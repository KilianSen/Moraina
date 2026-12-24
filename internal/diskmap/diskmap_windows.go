package diskmap

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fsctlGetVolumeBitmap      = 0x0009006F
	fsctlGetRetrievalPointers = 0x00090073
	fsctlGetExternalBacking   = 0x00090310
	// wofProviderFile is WOF's provider for files compressed in place
	// (WOF_PROVIDER_FILE).
	wofProviderFile = 2
	// bitmapChunk is how much of the volume bitmap one call returns: 8 Mi
	// clusters, 32 GiB of a volume with 4 KiB clusters.
	bitmapChunk = 1 << 20
	// pointersChunk holds 4096 extents per call.
	pointersChunk = 16 + 16*4096
)

// pointersBuf reuses the FSCTL_GET_RETRIEVAL_POINTERS output buffers: one
// per file would allocate gigabytes over a volume of millions of files.
var pointersBuf = sync.Pool{New: func() any {
	b := make([]byte, pointersChunk)
	return &b
}}

var procGetDiskFreeSpace = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetDiskFreeSpaceW")

func volumeGeometry(path string) (geometry, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return geometry{}, err
	}
	buf := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &buf[0], uint32(len(buf))); err != nil {
		return geometry{}, fmt.Errorf("volume of %s: %w", path, err)
	}
	root := windows.UTF16ToString(buf)
	switch windows.GetDriveType(&buf[0]) {
	case windows.DRIVE_REMOTE:
		return geometry{}, fmt.Errorf("%w: %s is a network drive; the server does not tell where files are on its disks", ErrUnsupported, root)
	case windows.DRIVE_CDROM:
		return geometry{}, fmt.Errorf("%w: %s is an optical drive", ErrUnsupported, root)
	}
	fsName := make([]uint16, windows.MAX_PATH+1)
	var serial uint32
	volErr := windows.GetVolumeInformation(&buf[0], nil, 0, &serial, nil, nil, &fsName[0], uint32(len(fsName)))
	var spc, bps, free, total uint32
	r, _, e := procGetDiskFreeSpace.Call(uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&spc)), uintptr(unsafe.Pointer(&bps)),
		uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&total)))
	if r == 0 {
		return geometry{}, fmt.Errorf("size of %s: %w", root, e)
	}
	cluster := int64(spc) * int64(bps)
	size := volumeSize(root)
	if size <= 0 {
		size = int64(total) * cluster
	}
	return geometry{
		root: root, fs: windows.UTF16ToString(fsName), total: size, clusterSize: cluster,
		vol: uint64(serial), volOK: volErr == nil,
	}, nil
}

var procNtQueryVolumeInformationFile = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryVolumeInformationFile")

// fileFsFullSizeInformationEx is FS_INFORMATION_CLASS
// FileFsFullSizeInformationEx (Windows 10 1809 and later).
const fileFsFullSizeInformationEx = 14

// volumeSize returns the size of the volume mounted at root, 0 if it
// cannot tell. GetDiskFreeSpace and GetDiskFreeSpaceEx give the size a
// disk quota leaves the user, which would cut the map short; the volume's
// actual size comes from FileFsFullSizeInformationEx, or, before Windows
// 10 1809, from IOCTL_DISK_GET_LENGTH_INFO (administrators only).
func volumeSize(root string) int64 {
	if n := actualVolumeSize(root); n > 0 {
		return n
	}
	h, err := volumeHandle(root, 0)
	if err != nil {
		return 0
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var length int64
	var n uint32
	if err := windows.DeviceIoControl(h, ioctlDiskGetLengthInfo, nil, 0, (*byte)(unsafe.Pointer(&length)), 8, &n, nil); err != nil || n < 8 {
		return 0
	}
	return length
}

// ioctlDiskGetLengthInfo is IOCTL_DISK_GET_LENGTH_INFO.
const ioctlDiskGetLengthInfo = 0x0007405C

// actualVolumeSize asks FileFsFullSizeInformationEx for the total
// allocation units of the volume, not those a quota leaves the user.
func actualVolumeSize(root string) int64 {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0
	}
	defer func() { _ = windows.CloseHandle(h) }()
	// FILE_FS_FULL_SIZE_INFORMATION_EX: eleven ULONGLONG counts, the
	// first ActualTotalAllocationUnits, then SectorsPerAllocationUnit and
	// BytesPerSector.
	var info struct {
		Units          [11]uint64
		SectorsPerUnit uint32
		BytesPerSector uint32
	}
	var iosb windows.IO_STATUS_BLOCK
	r, _, _ := procNtQueryVolumeInformationFile.Call(uintptr(h), uintptr(unsafe.Pointer(&iosb)),
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), fileFsFullSizeInformationEx)
	if r != 0 {
		return 0 // NTSTATUS: an older Windows, or a filesystem that does not answer
	}
	return int64(info.Units[0]) * int64(info.SectorsPerUnit) * int64(info.BytesPerSector)
}

// volumeHandle opens the volume itself for reading, which
// FSCTL_GET_VOLUME_BITMAP needs: opened with fewer rights, NTFS answers
// "incorrect function", and on a directory or file handle "access denied".
// Opening a volume for reading takes administrator rights; without them the
// map shows the scanned files only. flags are CreateFile's.
func volumeHandle(root string, flags uint32) (windows.Handle, error) {
	dev, err := volumeDevice(root)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(dev, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, flags, 0)
}

// volumeDevice returns the device of the volume mounted at root,
// \\?\Volume{guid}, which works for drive letters and folder mount points.
func volumeDevice(root string) (*uint16, error) {
	r, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	guid := make([]uint16, 64)
	if err := windows.GetVolumeNameForVolumeMountPoint(r, &guid[0], uint32(len(guid))); err != nil {
		return nil, err
	}
	return windows.UTF16PtrFromString(strings.TrimSuffix(windows.UTF16ToString(guid), `\`))
}

// openVolume opens a local NTFS volume raw for reading its MFT (mft.go),
// which takes administrator rights, like the MFT scan does.
func openVolume(ctx context.Context, geo geometry) (io.ReaderAt, func(), error) {
	p, err := windows.UTF16PtrFromString(geo.root)
	if err != nil {
		return nil, nil, err
	}
	switch windows.GetDriveType(p) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE:
	default:
		return nil, nil, fmt.Errorf("%s is not a local disk", geo.root)
	}
	h, err := volumeHandle(geo.root, windows.FILE_FLAG_SEQUENTIAL_SCAN)
	if err != nil {
		return nil, nil, &os.PathError{Op: "open", Path: geo.root, Err: err}
	}
	if err := flushVolume(ctx, geo.root); err != nil {
		_ = windows.CloseHandle(h)
		return nil, nil, err
	}
	f := os.NewFile(uintptr(h), geo.root)
	return f, func() { _ = f.Close() }, nil
}

// flushVolume writes out what the volume has in the cache only: reads of
// the raw volume see what is on disk, and records changed in the cache
// only (files written seconds ago) would be out of date. Flushing takes a
// handle with write access, which administrators get; nothing is written
// through it. Best effort, as in the MFT scan.
//
// With much unwritten data the flush can take long, and it cannot be
// cancelled: it runs on its own, and flushVolume stops waiting for it when
// ctx is done (returning ctx's error) or after flushWait (going on with
// what is on disk).
func flushVolume(ctx context.Context, root string) error {
	dev, err := volumeDevice(root)
	if err != nil {
		return nil //nolint:nilerr // best effort
	}
	h, err := windows.CreateFile(dev, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil //nolint:nilerr // best effort
	}
	return waitFlush(ctx, flushWait, func() {
		_ = windows.FlushFileBuffers(h)
		_ = windows.CloseHandle(h)
	})
}

// flushWait is how long the map waits for the volume's cache to be written.
const flushWait = 15 * time.Second

// waitFlush runs flush on its own goroutine and waits for it at most
// limit, or until ctx is done, which it returns the error of.
func waitFlush(ctx context.Context, limit time.Duration, flush func()) error {
	done := make(chan struct{})
	go func() {
		defer close(done)
		flush()
	}()
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

// volumeBitmap reads which clusters are in use, counting them per fine
// bucket as it goes: the bitmap itself (64 MiB for 2 TiB in 4 KiB
// clusters) is never held whole.
func volumeBitmap(ctx context.Context, geo geometry) (*bitmap, error) {
	h, err := volumeHandle(geo.root, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNoBitmap, err)
	}
	defer func() { _ = windows.CloseHandle(h) }()

	out := make([]byte, 16+bitmapChunk)
	var bm *bitmap
	var cpb uint64 // clusters per bucket
	var lcn int64
	for ctx.Err() == nil {
		var in [8]byte
		binary.LittleEndian.PutUint64(in[:], uint64(lcn))
		var n uint32
		err := windows.DeviceIoControl(h, fsctlGetVolumeBitmap, &in[0], 8, &out[0], uint32(len(out)), &n, nil)
		if err != nil && !errors.Is(err, windows.ERROR_MORE_DATA) {
			if bm == nil {
				return nil, fmt.Errorf("%w: %w", errNoBitmap, err)
			}
			return bm, nil
		}
		if n < 16 {
			break
		}
		start := binary.LittleEndian.Uint64(out[0:])
		size := binary.LittleEndian.Uint64(out[8:]) // clusters from start to the end
		if bm == nil {
			clusters := start + size
			cpb = max((clusters+fineBuckets-1)/fineBuckets, 1)
			buckets := (clusters + cpb - 1) / cpb
			bm = &bitmap{
				bucket: int64(cpb) * geo.clusterSize,
				used:   make([]int64, buckets),
				total:  int64(clusters) * geo.clusterSize,
			}
		}
		have := min(uint64(n-16)*8, size)
		countUsed(bm, out[16:], start, have, cpb, geo.clusterSize)
		if err == nil || have == 0 {
			break
		}
		lcn = int64(start + have)
	}
	if bm == nil {
		return nil, errNoBitmap
	}
	return bm, nil
}

// countUsed adds the set bits of b (clusters start to start+n) to the
// buckets they fall in.
func countUsed(bm *bitmap, b []byte, start, n, cpb uint64, cluster int64) {
	for off := uint64(0); off < n; {
		c := start + off
		bucket := c / cpb
		end := min((bucket+1)*cpb-start, n)
		if bucket < uint64(len(bm.used)) {
			bm.used[bucket] += int64(countBits(b, off, end)) * cluster
		}
		off = end
	}
}

// countBits counts the set bits of b from bit from (inclusive) to to.
func countBits(b []byte, from, to uint64) uint64 {
	var c uint64
	for from < to && from%8 != 0 {
		c += uint64(b[from/8] >> (from % 8) & 1)
		from++
	}
	for from+64 <= to {
		c += uint64(bits.OnesCount64(binary.LittleEndian.Uint64(b[from/8:])))
		from += 64
	}
	for from+8 <= to {
		c += uint64(bits.OnesCount8(b[from/8]))
		from += 8
	}
	for from < to {
		c += uint64(b[from/8] >> (from % 8) & 1)
		from++
	}
	return c
}

// fileExtents asks where the file's clusters are. Opening for attributes
// only works on files in use and without read access to the contents.
//
// A file the Windows Overlay Filter compressed (CompactOS, compact /exe)
// has an empty, sparse unnamed stream: its data is in the named stream
// WofCompressedData, which is asked instead. Only files that gave no
// extents have their reparse tag looked at, so other files cost nothing
// more.
func fileExtents(path string, geo geometry) ([]Extent, error) {
	h, err := openForExtents(path)
	if err != nil {
		return nil, err
	}
	if !onVolume(h, geo) {
		_ = windows.CloseHandle(h)
		return nil, errOtherVolume
	}
	ext, err := retrievalPointers(h, geo)
	if (err == nil && len(ext) == 0) || errors.Is(err, errNoExtents) {
		if isWOF(h) {
			_ = windows.CloseHandle(h)
			return streamExtents(path+":"+wofStream, geo)
		}
	}
	_ = windows.CloseHandle(h)
	return ext, err
}

// onVolume reports whether the open file is on the volume mapped: a
// link or junction the scan followed can lead to another volume, whose
// clusters would be drawn on this map. True when it cannot tell.
func onVolume(h windows.Handle, geo geometry) bool {
	if !geo.volOK {
		return true
	}
	var d windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &d); err != nil {
		return true
	}
	return uint64(d.VolumeSerialNumber) == geo.vol
}

// wofStream is the named stream WOF keeps a compressed file's data in.
const wofStream = "WofCompressedData"

// streamExtents returns the extents of one stream of a file.
func streamExtents(path string, geo geometry) ([]Extent, error) {
	h, err := openForExtents(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return retrievalPointers(h, geo)
}

func openForExtents(path string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

// isWOF reports whether the open file is compressed by the Windows
// Overlay Filter into its WofCompressedData stream. The filter hides its
// reparse point from the file's attributes and tag (even opened as a
// reparse point), so it is asked: FSCTL_GET_EXTERNAL_BACKING answers
// WOF_EXTERNAL_INFO with the provider, which fails for other files.
// WIMBoot files (provider WIM) have their data in an image file, not here.
func isWOF(h windows.Handle) bool {
	var out [64]byte
	var n uint32
	if err := windows.DeviceIoControl(h, fsctlGetExternalBacking, nil, 0, &out[0], uint32(len(out)), &n, nil); err != nil || n < 8 {
		return false
	}
	return binary.LittleEndian.Uint32(out[4:]) == wofProviderFile
}

// retrievalPointers asks FSCTL_GET_RETRIEVAL_POINTERS where the clusters
// of the open stream are.
func retrievalPointers(h windows.Handle, geo geometry) ([]Extent, error) {
	bp := pointersBuf.Get().(*[]byte) //nolint:errcheck // the pool only holds *[]byte
	defer pointersBuf.Put(bp)
	out := *bp
	var ext []Extent
	var vcn int64
	for {
		var in [8]byte
		binary.LittleEndian.PutUint64(in[:], uint64(vcn))
		var n uint32
		err := windows.DeviceIoControl(h, fsctlGetRetrievalPointers, &in[0], 8, &out[0], uint32(len(out)), &n, nil)
		switch {
		case errors.Is(err, windows.ERROR_HANDLE_EOF):
			if len(ext) == 0 {
				return nil, errNoExtents // resident in the MFT, or empty
			}
			return ext, nil
		case errors.Is(err, windows.ERROR_INVALID_FUNCTION), errors.Is(err, windows.ERROR_NOT_SUPPORTED):
			return nil, fmt.Errorf("%w: the %s filesystem does not tell where files are", ErrUnsupported, geo.fs)
		case err != nil && !errors.Is(err, windows.ERROR_MORE_DATA):
			return nil, err
		}
		if n < 16 {
			return ext, nil
		}
		count := binary.LittleEndian.Uint32(out[0:])
		prev := int64(binary.LittleEndian.Uint64(out[8:]))
		for i := range min(count, (n-16)/16) {
			e := out[16+16*i:]
			next := int64(binary.LittleEndian.Uint64(e[0:]))
			lcn := int64(binary.LittleEndian.Uint64(e[8:]))
			if lcn >= 0 && next > prev {
				ext = append(ext, Extent{Offset: lcn * geo.clusterSize, Length: (next - prev) * geo.clusterSize})
			}
			prev = next
		}
		if err == nil {
			return ext, nil
		}
		if prev <= vcn {
			return ext, nil // no progress: stop rather than loop
		}
		vcn = prev
	}
}

// extraMeta adds the NTFS master file table, which folder listings do not
// show, when it can be opened (with administrator rights).
func extraMeta(geo geometry) (File, bool) {
	if !strings.EqualFold(geo.fs, "NTFS") {
		return File{}, false
	}
	f := File{ID: NoNode, Name: "$MFT", Path: geo.root + "$MFT", Meta: true}
	if _, err := fileExtents(f.Path, geo); err != nil {
		return File{}, false
	}
	return f, true
}

func samePath(a, b string) bool { return strings.EqualFold(a, b) }

// longPath adds the \\?\ prefix so paths of MAX_PATH or more open, and
// names ending in a dot or space are not trimmed by Win32 (the scanner
// lists them through \\?\ too). Paths that already name a device are
// left alone.
func longPath(path string) string {
	switch {
	case strings.HasPrefix(path, `\\?\`), strings.HasPrefix(path, `\\.\`):
		return path
	case strings.HasPrefix(path, `\\`):
		return `\\?\UNC\` + path[2:]
	default:
		return `\\?\` + path
	}
}

// volID identifies the volume by its serial number; volOK is false when
// it is not known, and then no file is told apart.
type volID struct {
	vol   uint64
	volOK bool
}
