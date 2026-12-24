package dupes

import (
	"encoding/binary"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// FIEMAP, from linux/fiemap.h and linux/fs.h.
const (
	fsIocFiemap        = 0xC020660B
	fiemapExtentLast   = 0x1
	fiemapExtentShared = 0x2000
	// Extents that are no place on the device (not yet allocated, packed
	// in metadata): they say nothing about sharing.
	fiemapNoPlace   = 0x2 | 0x4 | 0x200 | 0x400 // unknown, delalloc, inline, tail
	fiemapHeader    = 32
	fiemapExtSize   = 56
	fiemapBatch     = 64
	fiemapMaxRounds = 16 // 1024 extents: enough to tell a clone
)

// cloneOf asks FIEMAP whether the file's extents are shared (Btrfs and XFS
// reflinks, snapshots). A file all of whose extents are shared gets a key
// from where they are: two reflinked copies have the same extents.
func cloneOf(f *os.File) cloneInfo {
	buf := make([]byte, fiemapHeader+fiemapExtSize*fiemapBatch)
	s := newShareScan()
	le := binary.NativeEndian
	for range fiemapMaxRounds {
		clear(buf)
		le.PutUint64(buf[0:], s.start)
		le.PutUint64(buf[8:], ^uint64(0)-s.start)
		le.PutUint32(buf[24:], fiemapBatch)
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), fsIocFiemap, uintptr(unsafe.Pointer(&buf[0]))) //nolint:gosec // G103: buf is the fiemap header and its extent array, sized for fm_extent_count
		if errno != 0 {
			return cloneInfo{}
		}
		mapped := min(le.Uint32(buf[20:]), fiemapBatch)
		if mapped == 0 {
			break
		}
		prev := s.start
		if s.batch(buf, mapped) || s.start <= prev {
			break
		}
	}
	return s.info()
}

// shareScan collects what FIEMAP tells about a file's extents.
type shareScan struct {
	key   *extentKey
	start uint64 // logical offset the next call starts at
	all   bool   // every extent with a place is shared
	some  bool   // some extent is shared
}

func newShareScan() *shareScan { return &shareScan{key: newExtentKey(), all: true} }

// batch reads mapped extents of a FIEMAP reply; it returns true at the
// file's last extent.
func (s *shareScan) batch(buf []byte, mapped uint32) bool {
	le := binary.NativeEndian
	last := false
	for i := range mapped {
		e := buf[fiemapHeader+fiemapExtSize*int(i):]
		logical, physical, length := le.Uint64(e[0:]), le.Uint64(e[8:]), le.Uint64(e[16:])
		flags := le.Uint32(e[40:])
		s.start = max(s.start, logical+length)
		last = flags&fiemapExtentLast != 0
		if flags&fiemapNoPlace != 0 {
			s.all = false
			continue
		}
		if flags&fiemapExtentShared != 0 {
			s.some = true
		} else {
			s.all = false
		}
		s.key.add(physical, length)
	}
	return last
}

// info makes the clone info: a key only when every extent is shared.
func (s *shareScan) info() cloneInfo {
	if !s.some {
		return cloneInfo{}
	}
	c := cloneInfo{shares: true}
	if s.all {
		c.key = s.key.sum()
	}
	return c
}
