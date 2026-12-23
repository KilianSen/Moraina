package watch

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// inotify watches folders one by one; fanotify, which watches a whole
// filesystem, needs CAP_SYS_ADMIN. Each folder costs one watch from the
// per-user limit fs.inotify.max_user_watches (8192 on older systems, about
// a million on newer ones), so a tree with more folders than that is not
// watched at all rather than partly.

const (
	watchMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO |
		unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF |
		unix.IN_ONLYDIR | unix.IN_DONT_FOLLOW | unix.IN_EXCL_UNLINK
	maxWatchesFile = "/proc/sys/fs/inotify/max_user_watches"
)

// Magic numbers of filesystems whose changes on the server, or on the
// host of a VM, inotify does not see: only changes made through this
// mount would be reported.
var remoteFS = map[int64]string{
	0x6969:     "an NFS share",
	0x517b:     "an SMB share",
	0xff534d42: "an SMB share",
	0xfe534d42: "an SMB share",
	0x00c36400: "a Ceph filesystem",
	0x5346414f: "an AFS filesystem",
	0x01021997: "a folder shared from the host (9p)",
	0x6a656a63: "a folder shared from the host (virtiofs)",
}

type linuxWatch struct {
	w    *Watcher
	fd   int
	file *os.File
	skip func(string) bool
	dev  uint64
	// wds maps watch descriptors to folders, paths to watch descriptors.
	wds   map[int]string
	paths map[string]int
	limit int
}

func start(w *Watcher, o Options) error {
	root := w.root
	var sfs unix.Statfs_t
	if err := unix.Statfs(root, &sfs); err != nil {
		return unavailable(fmt.Sprintf("the folder cannot be read: %v", err))
	}
	if what, ok := remoteFS[int64(sfs.Type)&0xffffffff]; ok { //nolint:unconvert // Type is int32 on some architectures
		return unavailable("the folder is on " + what + ", which does not report changes made elsewhere")
	}
	var st unix.Stat_t
	if err := unix.Stat(root, &st); err != nil {
		return unavailable(fmt.Sprintf("the folder cannot be read: %v", err))
	}
	dirs := []string{root}
	if o.Dirs != nil {
		dirs = o.Dirs()
	}
	limit := maxUserWatches()
	if limit > 0 && len(dirs) > limit {
		return unavailable(tooMany(len(dirs), limit))
	}
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return unavailable(fmt.Sprintf("inotify is not available: %v", err))
	}
	lw := &linuxWatch{
		w: w, fd: fd, skip: o.Skip, dev: uint64(st.Dev), //nolint:unconvert // Dev is uint32 on some architectures
		wds: map[int]string{}, paths: map[string]int{}, limit: limit,
	}
	for _, d := range dirs {
		if err := lw.addWatch(d); errors.Is(err, unix.ENOSPC) {
			_ = unix.Close(fd)
			return unavailable(tooMany(len(dirs), limit))
		}
	}
	if _, ok := lw.paths[root]; !ok {
		_ = unix.Close(fd)
		return unavailable("the folder cannot be watched")
	}
	// A non-blocking descriptor in an os.File goes through the runtime's
	// poller: Read parks the goroutine, and Close wakes it.
	lw.file = os.NewFile(uintptr(fd), "inotify")
	w.stop = func() { _ = lw.file.Close() }
	w.run(lw.loop)
	return nil
}

func tooMany(dirs, limit int) string {
	return fmt.Sprintf("the folder has %d subfolders, more than the system lets one program watch (%d); "+
		"raising fs.inotify.max_user_watches lifts the limit", dirs, limit)
}

// maxUserWatches reads the per-user inotify watch limit, or 0.
func maxUserWatches() int {
	b, err := os.ReadFile(maxWatchesFile)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

// addWatch watches the folder path. Folders that vanished or cannot be
// read are left out; ENOSPC (the watch limit) is returned.
func (lw *linuxWatch) addWatch(path string) error {
	wd, err := unix.InotifyAddWatch(lw.fd, path, watchMask)
	if err != nil {
		return err
	}
	if old, ok := lw.wds[wd]; ok && old != path {
		delete(lw.paths, old) // the same folder under a new name (moved)
	}
	lw.wds[wd] = path
	lw.paths[path] = wd
	return nil
}

// addTree watches a folder created (or moved in) after Start, and the
// folders inside it, on the same filesystem and not skipped. It reports
// whether the watch must stop: the watch limit was reached, so the tree
// is no longer fully watched. The caller stops and closes the
// descriptor; until then lw.fd stays valid (closing it here would let
// a later InotifyRmWatch hit a descriptor reused by something else).
func (lw *linuxWatch) addTree(path string) (stop bool) {
	if lw.skip != nil && lw.skip(path) {
		return false
	}
	var st unix.Stat_t
	if unix.Lstat(path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || uint64(st.Dev) != lw.dev { //nolint:unconvert // Dev is uint32 on some architectures
		return false
	}
	if err := lw.addWatch(path); err != nil {
		if errors.Is(err, unix.ENOSPC) {
			lw.w.fail(errors.New(tooMany(len(lw.wds)+1, lw.limit)))
			return true
		}
		return false
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Type()&fs.ModeType == fs.ModeDir {
			if lw.addTree(filepath.Join(path, e.Name())) {
				return true
			}
		}
	}
	return false
}

// dropTree forgets the watches of a folder moved away and of the folders
// inside it: their descriptors stay valid but would report the old paths.
func (lw *linuxWatch) dropTree(path string) {
	prefix := path + "/"
	for p, wd := range lw.paths {
		if p == path || strings.HasPrefix(p, prefix) {
			_, _ = unix.InotifyRmWatch(lw.fd, uint32(wd))
			delete(lw.paths, p)
			delete(lw.wds, wd)
		}
	}
}

func (lw *linuxWatch) loop() {
	w := lw.w
	buf := make([]byte, 256<<10)
	for {
		n, err := lw.file.Read(buf)
		if err != nil {
			if !w.closing() && !errors.Is(err, os.ErrClosed) {
				w.fail(fmt.Errorf("watching %s failed: %w", w.root, err))
			}
			_ = lw.file.Close()
			return
		}
		if stop := lw.parse(buf[:n]); stop {
			_ = lw.file.Close()
			return
		}
	}
}

// parse handles one read of inotify events and reports whether the watch
// must stop (the root went away, or the watch limit was reached).
func (lw *linuxWatch) parse(buf []byte) bool {
	w := lw.w
	const hdr = unix.SizeofInotifyEvent
	for off := 0; off+hdr <= len(buf); {
		ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off])) //nolint:gosec // G103: off+hdr <= len(buf) was checked; the kernel's event layout
		end := off + hdr + int(ev.Len)
		if end > len(buf) {
			return false
		}
		name := string(bytes.TrimRight(buf[off+hdr:end], "\x00"))
		off = end
		mask := ev.Mask
		if mask&unix.IN_Q_OVERFLOW != 0 {
			w.add(w.root, true)
			continue
		}
		dir, ok := lw.wds[int(ev.Wd)]
		if !ok {
			continue
		}
		switch {
		case mask&unix.IN_IGNORED != 0:
			delete(lw.wds, int(ev.Wd))
			if lw.paths[dir] == int(ev.Wd) {
				delete(lw.paths, dir)
			}
			if dir == w.root {
				w.fail(errors.New("the folder was deleted or moved"))
				return true
			}
			continue
		case mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0:
			if dir == w.root {
				w.fail(errors.New("the folder was deleted or moved"))
				return true
			}
			continue // the event in its parent reports it
		}
		path := dir
		if name != "" {
			path = filepath.Join(dir, name)
		}
		if mask&unix.IN_ISDIR != 0 {
			switch {
			case mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0:
				if lw.addTree(path) {
					return true
				}
			case mask&unix.IN_MOVED_FROM != 0:
				lw.dropTree(path)
			}
		}
		w.add(path, false)
	}
	return false
}

// closing reports whether Close was called.
func (w *Watcher) closing() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stopped
}
