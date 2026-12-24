package diskmap

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"diskvis/internal/volumes"

	"golang.org/x/sys/unix"
)

// FIEMAP, from linux/fiemap.h and linux/fs.h.
const (
	fsIocFiemap      = 0xC020660B
	fiemapMaxOffset  = ^uint64(0)
	fiemapExtentLast = 0x1
	// Extents whose physical position is not a real place on the device:
	// not yet allocated (delayed allocation), packed in metadata.
	fiemapExtentUnknown  = 0x2
	fiemapExtentDelalloc = 0x4
	fiemapExtentInline   = 0x200
	fiemapExtentTail     = 0x400
	fiemapExtentShared   = 0x2000
	fiemapHeader         = 32
	fiemapExtentSize     = 56
	fiemapBatch          = 256
)

// fiemapBuf reuses the FIEMAP buffers: one per file would allocate
// gigabytes over a volume of millions of files.
var fiemapBuf = sync.Pool{New: func() any {
	b := make([]byte, fiemapHeader+fiemapExtentSize*fiemapBatch)
	return &b
}}

func volumeGeometry(path string) (geometry, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return geometry{}, err
	}
	// The field types differ between architectures (int32 on 386 and
	// arm, unsigned on some others), hence the conversions.
	frsize := int64(st.Frsize) //nolint:unconvert // int32 on 386 and arm
	if frsize <= 0 {
		frsize = int64(st.Bsize) //nolint:unconvert // int32 on 386 and arm
	}
	// statfs leaves out what the filesystem keeps for itself (ext4: the
	// inode tables, bitmaps and journal, a percent or two), but FIEMAP
	// gives places on the whole device: with the statfs size, files at the
	// end of the volume would fall off the map. The device's size is the
	// map's extent when the filesystem is on one.
	total := max(int64(st.Blocks)*frsize, deviceSize(path))
	root, fsType := mountPoint(path)
	geo := geometry{
		root: root, fs: fsName(uint32(st.Type), fsType),
		total: total, clusterSize: int64(st.Bsize), //nolint:unconvert // int32 on 386 and arm
	}
	var ds unix.Stat_t
	if unix.Stat(path, &ds) == nil {
		geo.vol, geo.volOK = uint64(ds.Dev), true //nolint:unconvert // uint32 on some architectures
	}
	return geo, nil
}

// onVolume reports whether the file open as fd (at path) is on the
// filesystem mapped. With "cross filesystems" or followed links the scan
// holds files of other filesystems, whose FIEMAP positions are places on
// their own device. A device other than the root's can still be the same
// filesystem: a Btrfs subvolume has a device number of its own, whether
// mounted (then from the same source) or not (then under the root's mount
// point). True when it cannot tell.
func onVolume(fd int, path string, geo geometry) bool {
	if !geo.volOK {
		return true
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil {
		return true
	}
	dev := uint64(st.Dev) //nolint:unconvert // uint32 on some architectures
	if dev == geo.vol {
		return true
	}
	key := fsKey{geo.root, geo.vol, dev}
	if v, ok := sameFS.Load(key); ok {
		return v.(bool) //nolint:errcheck,forcetypeassert // the map only holds bools
	}
	same := sameFilesystem(path, geo)
	sameFS.Store(key, same)
	return same
}

// sameFS caches sameFilesystem's answers by fsKey: the mount table is read
// once per other device, not once per file.
var sameFS sync.Map

type fsKey struct {
	root         string
	rootDev, dev uint64
}

// sameFilesystem tells whether path, on a device other than the mapped
// root's, is still on the mapped filesystem (a Btrfs subvolume).
func sameFilesystem(path string, geo geometry) bool {
	point, _ := mountPoint(path)
	if point == geo.root {
		return true // no mount in between: a subvolume inside this one
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var mine, theirs *volumes.MountInfo
	mounts := volumes.ParseMountInfo(f)
	for i := range mounts {
		switch mounts[i].Point {
		case geo.root:
			mine = &mounts[i]
		case point:
			theirs = &mounts[i]
		}
	}
	return sameSource(mine, theirs)
}

// sameSource reports whether two mounts are of one Btrfs filesystem (two
// subvolumes mounted from the same device). Other filesystems on another
// device are another volume.
func sameSource(a, b *volumes.MountInfo) bool {
	return a != nil && b != nil && a.FSType == "btrfs" && b.FSType == "btrfs" &&
		a.Source != "" && a.Source == b.Source
}

// deviceSize returns the size of the block device the filesystem of path
// is on, from sysfs (readable by anyone), or 0 when it is on none (tmpfs,
// network filesystems, Btrfs with its anonymous device numbers).
func deviceSize(path string) int64 {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return 0
	}
	dev := uint64(st.Dev) //nolint:unconvert // uint32 on some architectures
	b, err := os.ReadFile(fmt.Sprintf("/sys/dev/block/%d:%d/size", unix.Major(dev), unix.Minor(dev)))
	if err != nil {
		return 0
	}
	sectors, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || sectors <= 0 {
		return 0
	}
	return sectors * 512 // sysfs counts 512-byte sectors whatever the device's
}

// fsName names the filesystem by its statfs magic number. ext2, ext3 and
// ext4 share theirs: the type the mount table gives tells them apart (the
// advice differs: e4defrag works on ext4 only).
func fsName(magic uint32, mountType string) string {
	name := fsNames[magic]
	if magic == extMagic {
		switch mountType {
		case "ext2", "ext3", "ext4":
			return mountType
		}
	}
	return name
}

// extMagic is the statfs magic number of ext2, ext3 and ext4.
const extMagic = 0xEF53

// mountPoint returns the mount point of the filesystem path is on (the
// longest mount point that contains it) and its type in the mount table,
// or path and "" when it cannot tell.
func mountPoint(path string) (string, string) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path, ""
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return path, ""
	}
	defer func() { _ = f.Close() }()
	best, fsType := "", ""
	for _, m := range volumes.ParseMountInfo(f) {
		if (abs == m.Point || strings.HasPrefix(abs, strings.TrimSuffix(m.Point, "/")+"/")) && len(m.Point) > len(best) {
			best, fsType = m.Point, m.FSType
		}
	}
	if best == "" {
		return path, ""
	}
	return best, fsType
}

// fsNames names the filesystems by their statfs magic number.
var fsNames = map[uint32]string{
	extMagic: "ext2/3/4", 0x58465342: "XFS", 0x9123683E: "Btrfs", 0xF2F52010: "F2FS",
	0x2FC12FC1: "ZFS", 0x01021994: "tmpfs", 0x6969: "NFS", 0xFF534D42: "CIFS",
	0x65735546: "FUSE", 0x794C7630: "overlayfs", 0x4D44: "FAT", 0x2011BAB0: "exFAT",
	0x5346544E: "NTFS", 0x7366746E: "NTFS", 0x01021997: "9P",
}

// volumeBitmap: Linux has no unprivileged call for a filesystem's free
// space map; the map shows the scanned files only.
func volumeBitmap(context.Context, geometry) (*bitmap, error) {
	return nil, errNoBitmap
}

// fileExtents asks the filesystem where the file's data is (FIEMAP). It
// needs the file opened, so files the user cannot read are unreadable here.
func fileExtents(path string, geo geometry) ([]Extent, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(fd) }()
	if !onVolume(fd, path, geo) {
		return nil, errOtherVolume
	}

	bp := fiemapBuf.Get().(*[]byte) //nolint:errcheck // the pool only holds *[]byte
	defer fiemapBuf.Put(bp)
	buf := *bp
	var ext []Extent
	var start uint64
	for {
		clear(buf)
		le := binary.NativeEndian
		le.PutUint64(buf[0:], start)
		le.PutUint64(buf[8:], fiemapMaxOffset-start)
		le.PutUint32(buf[24:], fiemapBatch)                                                                     // fm_extent_count
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), fsIocFiemap, uintptr(unsafe.Pointer(&buf[0]))) //nolint:gosec // G103: buf is the fiemap header and its extent array, sized for fm_extent_count
		if errno != 0 {
			if errors.Is(errno, unix.EOPNOTSUPP) || errors.Is(errno, unix.ENOTTY) || errors.Is(errno, unix.EINVAL) {
				return nil, fmt.Errorf("%w: %s does not tell where files are (no FIEMAP)", ErrUnsupported, fsLabel(geo.fs))
			}
			return nil, errno
		}
		mapped := le.Uint32(buf[20:])
		if mapped == 0 {
			break
		}
		// The next call starts after the last extent seen. Some
		// filesystems leave FIEMAP_EXTENT_LAST off; they answer the next
		// call with no extents, which ends the loop. A batch that does not
		// move start forward (a zero length extent) would repeat forever,
		// so it ends the loop too.
		prev := start
		last := false
		for i := range min(mapped, fiemapBatch) {
			e := buf[fiemapHeader+fiemapExtentSize*int(i):]
			logical, physical, length := le.Uint64(e[0:]), le.Uint64(e[8:]), le.Uint64(e[16:])
			flags := le.Uint32(e[40:])
			start = max(start, logical+length)
			last = flags&fiemapExtentLast != 0
			if flags&(fiemapExtentUnknown|fiemapExtentDelalloc|fiemapExtentInline|fiemapExtentTail) != 0 {
				continue
			}
			ext = append(ext, Extent{
				Offset: int64(physical), Length: int64(length),
				Shared: flags&fiemapExtentShared != 0,
			})
		}
		if last || start <= prev {
			break
		}
	}
	if len(ext) == 0 {
		return nil, errNoExtents
	}
	return ext, nil
}

func extraMeta(geometry) (File, bool) { return File{}, false }

func samePath(a, b string) bool { return a == b }

func fsLabel(fs string) string {
	if fs == "" {
		return "this filesystem"
	}
	return fs
}

// openVolume: NTFS volumes on Linux (ntfs3, ntfs-3g) are mapped through
// FIEMAP like any other; reading the MFT raw would need root.
func openVolume(context.Context, geometry) (io.ReaderAt, func(), error) { return nil, nil, errNoMFT }

// volID identifies the filesystem by the device of the mapped root; volOK
// is false when it is not known, and then no file is told apart.
type volID struct {
	vol   uint64
	volOK bool
}
