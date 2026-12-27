//go:build unix

package scan

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

type volInfo struct{}

func newVolInfo(string) *volInfo { return &volInfo{} }

// countLinks does nothing: the listing has link counts, so addEntry counts
// each hard link once.
func (*volInfo) countLinks(string, []entry, func(int) bool) {}

// linksByID, tracksLinks, noteLinks, endScan and markCounted are for
// Windows, whose listings have no link counts (see list_windows.go).
func (*volInfo) linksByID(string) bool                          { return false }
func (*volInfo) tracksLinks(string) bool                        { return false }
func (*volInfo) noteLinks([]linkNote)                           {}
func (*volInfo) endScan(func(ino uint64, carrier, link uint32)) {}
func (*volInfo) markCounted([]uint64)                           {}

// devOf returns the device a file lives on, to detect mount points.
func devOf(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}

// linkPath returns the path to pass to os.Readlink.
func linkPath(path string) string { return path }

// listDir reads a directory and lstats every entry relative to it
// (fstatat), which spares the kernel resolving the whole path again for
// every entry and works below paths longer than PATH_MAX.
// TODO: getattrlistbulk on macOS returns attributes with the listing.
func listDir(path string, _ *volInfo) ([]entry, error) {
	fd, err := openDir(path)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() { _ = f.Close() }()
	des, err := f.ReadDir(-1) // unlike os.ReadDir, does not sort
	out := make([]entry, 0, len(des))
	var st unix.Stat_t
	for _, d := range des {
		e := entry{name: d.Name(), hidden: isDotHidden(d.Name())}
		if serr := ignoringEINTR(func() error { return unix.Fstatat(fd, e.name, &st, unix.AT_SYMLINK_NOFOLLOW) }); serr != nil {
			if errors.Is(serr, unix.ENOENT) {
				continue // vanished between listing and stat
			}
			// Listed but not readable, e.g. in a directory with read but no
			// search permission: keep what the listing knows, and flag the
			// directory rather than have it look complete.
			err = cmp.Or(err, error(&fs.PathError{Op: "lstat", Path: path + "/" + e.name, Err: serr}))
			e.link = d.Type()&fs.ModeSymlink != 0
			e.dir = !e.link && d.IsDir()
			out = append(out, e)
			continue
		}
		e.mtime = int64(st.Mtim.Sec)
		e.dev = uint64(st.Dev)
		e.ino, e.nlink = st.Ino, uint64(st.Nlink)
		e.cloud = dataless(&st)
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFLNK:
			e.link = true
			e.target = readlinkat(fd, e.name)
		case unix.S_IFDIR:
			e.dir = true
		default:
			e.size = st.Size
			e.alloc = st.Blocks * 512
		}
		out = append(out, e)
	}
	return out, err
}

const openDirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC

// openDir opens a directory for listing. A path too long for the kernel
// is opened one piece at a time, each relative to the previous one.
func openDir(path string) (int, error) {
	var fd int
	err := ignoringEINTR(func() (err error) {
		fd, err = unix.Open(path, openDirFlags, 0)
		return err
	})
	if !errors.Is(err, unix.ENAMETOOLONG) {
		return fd, err
	}
	return openLong(path, 1024)
}

// openLong opens path in pieces of at most chunk bytes.
func openLong(path string, chunk int) (int, error) {
	dirfd := unix.AT_FDCWD
	for rest := path; rest != ""; {
		part := rest
		if len(part) > chunk {
			i := strings.LastIndexByte(part[:chunk], '/')
			if i <= 0 { // one name longer than chunk: take it whole
				i = strings.IndexByte(part[1:], '/') + 1
				if i <= 0 {
					i = len(part)
				}
			}
			part = rest[:i]
		}
		rest = strings.TrimLeft(rest[len(part):], "/")
		var fd int
		err := ignoringEINTR(func() (err error) {
			fd, err = unix.Openat(dirfd, part, openDirFlags, 0)
			return err
		})
		if dirfd != unix.AT_FDCWD {
			_ = unix.Close(dirfd)
		}
		if err != nil {
			return -1, err
		}
		dirfd = fd
	}
	return dirfd, nil
}

// readlinkat returns where the link name in the directory fd points, or "".
func readlinkat(fd int, name string) string {
	for size := 256; size <= 1<<16; size *= 4 {
		buf := make([]byte, size)
		var n int
		err := ignoringEINTR(func() (err error) {
			n, err = unix.Readlinkat(fd, name, buf)
			return err
		})
		if err != nil {
			return ""
		}
		if n < size {
			return string(buf[:n])
		}
	}
	return ""
}

// ignoringEINTR retries fn while it is interrupted by a signal, as the os
// package does: Go's preemption signals interrupt slow calls on network
// and FUSE filesystems.
func ignoringEINTR(fn func() error) error {
	for {
		if err := fn(); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
