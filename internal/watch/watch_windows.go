package watch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// localBufSize is the notification buffer for a local folder. A larger
// buffer overflows later during a burst (unpacking an archive, a build);
// each change takes about 20 bytes plus its relative path. Tests shrink it.
var localBufSize = 1 << 20

const (
	// remoteBufSize is the most SMB carries: ReadDirectoryChangesW fails
	// with ERROR_INVALID_PARAMETER for more on a network folder.
	remoteBufSize = 64 << 10

	notifyFilter = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE
)

// winWatch is a recursive ReadDirectoryChangesW on the root, with
// overlapped I/O so that Close can stop it, and two buffers: the next read
// is issued before the last one is parsed, so no change happens unwatched.
type winWatch struct {
	w      *Watcher
	dir    windows.Handle
	stopEv windows.Handle
	bufs   [2][]byte
	ovs    [2]windows.Overlapped
}

func start(w *Watcher, _ Options) error {
	root := w.root
	remote := isRemote(root)
	p, err := windows.UTF16PtrFromString(longPath(root))
	if err != nil {
		return err
	}
	dir, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return unavailable(fmt.Sprintf("the folder cannot be opened for watching: %v", err))
	}
	ww := &winWatch{w: w, dir: dir}
	size := localBufSize
	if remote {
		size = remoteBufSize
		w.note = "This is a network folder: the server may not report every change."
	}
	cleanup := func() {
		for i := range ww.ovs {
			if ww.ovs[i].HEvent != 0 {
				_ = windows.CloseHandle(ww.ovs[i].HEvent)
			}
		}
		if ww.stopEv != 0 {
			_ = windows.CloseHandle(ww.stopEv)
		}
		_ = windows.CloseHandle(dir)
	}
	for i := range ww.bufs {
		ww.bufs[i] = make([]byte, size)
		if ww.ovs[i].HEvent, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
			cleanup()
			return err
		}
	}
	if ww.stopEv, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		cleanup()
		return err
	}
	// The first read is issued here, so that a folder that cannot be
	// watched (a file system without change notification) fails Start.
	if err := ww.issue(0); err != nil {
		cleanup()
		if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
			return unavailable("this drive does not report changes")
		}
		return unavailable(fmt.Sprintf("watching the folder failed: %v", err))
	}
	w.stop = func() { _ = windows.SetEvent(ww.stopEv) }
	w.run(func() {
		defer cleanup()
		ww.loop()
	})
	return nil
}

// issue starts an overlapped read into buffer i.
func (ww *winWatch) issue(i int) error {
	ov := &ww.ovs[i]
	ev := ov.HEvent
	*ov = windows.Overlapped{HEvent: ev}
	if err := windows.ResetEvent(ev); err != nil {
		return err
	}
	buf := ww.bufs[i]
	return windows.ReadDirectoryChanges(ww.dir, &buf[0], uint32(len(buf)), true, notifyFilter, nil, ov, 0)
}

func (ww *winWatch) loop() {
	w := ww.w
	cur := 0
	for {
		ov := &ww.ovs[cur]
		ev, err := windows.WaitForMultipleObjects([]windows.Handle{ov.HEvent, ww.stopEv}, false, windows.INFINITE)
		if err != nil || ev != windows.WAIT_OBJECT_0 {
			// Stopped (or the wait failed): cancel the read and wait for it,
			// since the kernel writes into the buffer until it completes.
			_ = windows.CancelIoEx(ww.dir, ov)
			var n uint32
			_ = windows.GetOverlappedResult(ww.dir, ov, &n, true)
			if err != nil {
				w.fail(err)
			}
			return
		}
		var n uint32
		err = windows.GetOverlappedResult(ww.dir, ov, &n, false)
		overflow := false
		switch {
		case errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR):
			overflow = true // the system's own buffer overflowed
		case err != nil:
			w.fail(fmt.Errorf("watching %s failed: %w", w.root, err))
			return
		case n == 0:
			overflow = true // our buffer was too small for the changes
		}
		next := 1 - cur
		if err := ww.issue(next); err != nil {
			w.fail(fmt.Errorf("watching %s failed: %w", w.root, err))
			return
		}
		if overflow {
			w.add(w.root, true)
		} else {
			parseNotify(ww.bufs[cur][:n], w.root, w.add)
		}
		cur = next
	}
}

// parseNotify reads FILE_NOTIFY_INFORMATION records:
//
//	0 NextEntryOffset uint32
//	4 Action          uint32
//	8 FileNameLength  uint32 (bytes)
//	12 FileName       [FileNameLength/2]uint16, relative to the root
//
// Every offset is checked against the buffer.
func parseNotify(buf []byte, root string, add func(path string, overflow bool)) {
	le := binary.LittleEndian
	for off := 0; off >= 0 && off < len(buf); {
		b := buf[off:]
		if len(b) < 12 {
			return
		}
		next := int(le.Uint32(b[0:4]))
		nameLen := int(le.Uint32(b[8:12]))
		nameEnd := 12 + nameLen
		if nameLen%2 != 0 || nameEnd > len(b) {
			return
		}
		if nameLen > 0 {
			name := unsafe.Slice((*uint16)(unsafe.Pointer(&b[12])), nameLen/2) //nolint:gosec // G602: nameEnd <= len(b) was checked
			add(filepath.Join(root, windows.UTF16ToString(name)), false)
		}
		if next <= 0 {
			return
		}
		off += next
	}
}

// isRemote reports whether path is on a network share.
func isRemote(path string) bool {
	if strings.HasPrefix(path, `\\`) && !strings.HasPrefix(path, `\\?\`) && !strings.HasPrefix(path, `\\.\`) {
		return true
	}
	vol := filepath.VolumeName(path)
	if vol == "" {
		return false
	}
	p, err := windows.UTF16PtrFromString(vol + `\`)
	return err == nil && windows.GetDriveType(p) == windows.DRIVE_REMOTE
}

// longPath adds the \\?\ prefix so paths longer than MAX_PATH work.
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
