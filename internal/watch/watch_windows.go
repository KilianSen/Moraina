package watch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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

	// FILE_NOTIFY_CHANGE_ATTRIBUTES reports what changes a file's
	// allocation without its size or time (a cloud file freed or
	// downloaded, NTFS compression, sparse) and its hidden flag.
	notifyFilter = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE |
		windows.FILE_NOTIFY_CHANGE_ATTRIBUTES
)

// winWatch is a recursive ReadDirectoryChangesW on the root, with
// overlapped I/O so that Close can stop it.
//
// After the first call the system records changes in a buffer of the same
// size until the next call, so none is missed between calls. The loop
// uses that to batch: after a read completes it waits batchDelay before
// the next, and a burst of thousands of changes costs a few calls instead
// of one per change.
type winWatch struct {
	w      *Watcher
	dir    windows.Handle
	stopEv windows.Handle
	buf    []byte
	ov     windows.Overlapped

	// Device notifications (device_windows.go): devEv is set when the
	// notifier handed over devNext; ackEv once the handle was closed for a
	// removal. notify is the registration, 0 if there is none.
	devEv   windows.Handle
	ackEv   windows.Handle
	devMu   sync.Mutex
	devNext devEvent
	notify  uintptr
	exited  atomic.Bool

	parser notifyParser

	// final is the folder's path as the system had it at Start (links
	// resolved), "" if it could not be told. The folder itself may be
	// renamed or moved while it is watched (FILE_SHARE_DELETE), which no
	// change notification reports: the loop compares the path again
	// after each read and every rootCheck.
	final string
}

// rootCheck is how often, in ms, the loop checks that the folder was not
// renamed or moved while nothing changed in it.
var rootCheck uint32 = 2000

// finalPath returns the path of the folder open as h, "" on error.
func finalPath(h windows.Handle) string {
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0) // FILE_NAME_NORMALIZED, VOLUME_NAME_DOS
		switch {
		case err != nil || n == 0:
			return ""
		case int(n) >= len(buf):
			buf = make([]uint16, n+1)
		default:
			return windows.UTF16ToString(buf[:n])
		}
	}
}

// moved reports whether the watched folder is no longer where it was at
// Start: renamed, or moved elsewhere (a folder above it renamed cannot
// be: the open folder keeps that from happening; see openDir).
// It returns the error to stop with, nil if the folder is where it was.
func (ww *winWatch) moved() error {
	if ww.final == "" || ww.dir == 0 {
		return nil
	}
	now := finalPath(ww.dir)
	if now == "" || strings.EqualFold(now, ww.final) {
		return nil
	}
	return fmt.Errorf("%w (to %s); scan it again there", ErrMoved, stripLong(now))
}

// batchDelay is how long changes collect between two reads.
const batchDelay = 50 // ms

// openDir opens the folder for watching. FILE_SHARE_DELETE lets others
// rename or delete the folder itself meanwhile (see winWatch.moved). A
// folder above it cannot be renamed while it is open, with or without
// FILE_SHARE_DELETE: NTFS refuses to rename a folder while anything in
// its subtree is open (ERROR_ACCESS_DENIED), whatever the sharing mode.
// Stopping the watch lets go of it.
func openDir(root string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(longPath(root))
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
}

func start(w *Watcher, _ Options) error {
	root := w.root
	remote := isRemote(root)
	dir, err := openDir(root)
	if err != nil {
		return unavailable(fmt.Sprintf("the folder cannot be opened for watching: %v", err))
	}
	ww := &winWatch{w: w, dir: dir, final: finalPath(dir)}
	ww.parser = notifyParser{root: root, add: w.add, rename: w.renamed}
	size := localBufSize
	if remote {
		size = remoteBufSize
		w.note = "This is a network folder: the server may not report every change."
	}
	ww.buf = make([]byte, size)
	if ww.ov.HEvent, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		ww.close()
		return err
	}
	if ww.stopEv, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		ww.close()
		return err
	}
	if ww.devEv, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
		ww.close()
		return err
	}
	if ww.ackEv, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
		ww.close()
		return err
	}
	// The first read is issued here, so that a folder that cannot be
	// watched (a file system without change notification) fails Start.
	if err := ww.issue(); err != nil {
		ww.close()
		if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
			return unavailable("this drive does not report changes")
		}
		return unavailable(fmt.Sprintf("watching the folder failed: %v", err))
	}
	// Network folders send no device notifications.
	if !remote {
		ww.notify = devices.register(ww)
	}
	w.stop = ww.signalStop
	w.run(func() {
		defer ww.close()
		ww.loop()
	})
	return nil
}

// close lets go of the watch's handles once its loop is over (or Start
// failed). Under devMu, which signalStop and the notifier hold to check
// exited before they signal: neither touches a handle closed here, whose
// value the system may already have handed out again. A removal query
// waiting for the folder to be let go (device, on its own handle to
// ackEv) is answered at once: the folder is closed here too.
func (ww *winWatch) close() {
	devices.unregister(ww.notify)
	ww.devMu.Lock()
	ww.exited.Store(true)
	if ww.ackEv != 0 {
		_ = windows.SetEvent(ww.ackEv)
	}
	ww.devMu.Unlock()
	for _, h := range []windows.Handle{ww.ov.HEvent, ww.stopEv, ww.devEv, ww.ackEv, ww.dir} {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
	}
}

// signalStop asks the loop to stop, unless it is over already (the drive
// was removed, watching failed) and stopEv is closed.
func (ww *winWatch) signalStop() {
	ww.devMu.Lock()
	defer ww.devMu.Unlock()
	if !ww.exited.Load() {
		_ = windows.SetEvent(ww.stopEv)
	}
}

// issue starts an overlapped read.
func (ww *winWatch) issue() error {
	ev := ww.ov.HEvent
	ww.ov = windows.Overlapped{HEvent: ev}
	if err := windows.ResetEvent(ev); err != nil {
		return err
	}
	return windows.ReadDirectoryChanges(ww.dir, &ww.buf[0], uint32(len(ww.buf)), true, notifyFilter, nil, &ww.ov, 0)
}

// cancel cancels the pending read and waits for it, since the kernel
// writes into the buffer until it completes.
func (ww *winWatch) cancel() {
	_ = windows.CancelIoEx(ww.dir, &ww.ov)
	var n uint32
	_ = windows.GetOverlappedResult(ww.dir, &ww.ov, &n, true)
}

// drain cancels the pending read for a device event. A read that completed
// meanwhile is not dropped: its changes are reported, and if they cannot
// be told (the system's buffer overflowed) the whole folder is.
func (ww *winWatch) drain() {
	_ = windows.CancelIoEx(ww.dir, &ww.ov)
	var n uint32
	err := windows.GetOverlappedResult(ww.dir, &ww.ov, &n, true)
	switch {
	case errors.Is(err, windows.ERROR_OPERATION_ABORTED):
		// Cancelled before anything changed.
	case err == nil && n > 0:
		ww.parser.parse(ww.buf[:n])
	default:
		ww.parser.overflowed()
		ww.w.add(ww.w.root, true)
	}
}

func (ww *winWatch) loop() {
	w := ww.w
	for {
		ev, err := windows.WaitForMultipleObjects([]windows.Handle{ww.ov.HEvent, ww.stopEv, ww.devEv}, false, rootCheck)
		if err == nil && ev == uint32(windows.WAIT_TIMEOUT) {
			if err := ww.moved(); err != nil {
				ww.cancel()
				w.fail(err)
				return
			}
			continue
		}
		if err == nil && ev == windows.WAIT_OBJECT_0+2 {
			ww.drain()
			if !ww.suspend() {
				return
			}
			continue
		}
		if err != nil || ev != windows.WAIT_OBJECT_0 {
			// Stopped (or the wait failed).
			ww.cancel()
			if err != nil {
				w.fail(err)
			}
			return
		}
		if !ww.completed() {
			return
		}
		ev, _ = windows.WaitForMultipleObjects([]windows.Handle{ww.stopEv, ww.devEv}, false, batchDelay)
		switch ev {
		case windows.WAIT_OBJECT_0:
			return // stopped; no read is pending
		case windows.WAIT_OBJECT_0 + 1:
			if !ww.suspend() {
				return
			}
			continue // suspend issued the next read
		}
		if err := ww.issue(); err != nil {
			w.fail(fmt.Errorf("watching %s failed: %w", w.root, err))
			return
		}
	}
}

// completed reports the changes of the read that completed, and whether
// watching goes on: not if the read failed or the folder was renamed.
func (ww *winWatch) completed() bool {
	w := ww.w
	var n uint32
	err := windows.GetOverlappedResult(ww.dir, &ww.ov, &n, false)
	switch {
	case errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR), err == nil && n == 0:
		ww.parser.overflowed()
		w.add(w.root, true) // the system's buffer overflowed
	case err != nil:
		w.fail(fmt.Errorf("watching %s failed: %w", w.root, err))
		return false
	default:
		ww.parser.parse(ww.buf[:n])
	}
	if err := ww.moved(); err != nil {
		// What it reported has the old paths, which the tree has: those
		// changes stand. Nothing later would.
		w.fail(err)
		return false
	}
	return true
}

// suspend follows a device event while no read is pending: for a removal
// it closes the folder and waits until the removal was vetoed (then opens
// it again, issues a read and reports false only if that fails) or
// completed, or the watch is stopped (false).
func (ww *winWatch) suspend() bool {
	w := ww.w
	for {
		switch ww.takeDevice() {
		case devGone:
			w.fail(ErrDriveRemoved)
			return false
		case devRemoving:
			if ww.dir != 0 {
				_ = windows.CloseHandle(ww.dir)
				ww.dir = 0
			}
			_ = windows.SetEvent(ww.ackEv)
		case devVetoed:
			if ww.dir == 0 {
				return ww.reopen()
			}
		}
		if ww.dir != 0 {
			// Nothing to wait for: an event that changed nothing.
			if err := ww.issue(); err != nil {
				w.fail(fmt.Errorf("watching %s failed: %w", w.root, err))
				return false
			}
			return true
		}
		ev, err := windows.WaitForMultipleObjects([]windows.Handle{ww.stopEv, ww.devEv}, false, windows.INFINITE)
		if err != nil || ev != windows.WAIT_OBJECT_0+1 {
			return false
		}
	}
}

// reopen opens the folder again after a vetoed removal, with a new
// registration for device notifications, and reports the whole folder as
// changed: what changed while it was closed was not seen.
func (ww *winWatch) reopen() bool {
	w := ww.w
	dir, err := openDir(w.root)
	if err != nil {
		w.fail(fmt.Errorf("watching %s failed: %w", w.root, err))
		return false
	}
	ww.dir = dir
	devices.unregister(ww.notify)
	ww.notify = devices.register(ww)
	if err := ww.issue(); err != nil {
		w.fail(fmt.Errorf("watching %s failed: %w", w.root, err))
		return false
	}
	w.add(w.root, true)
	return true
}

// The actions of FILE_NOTIFY_INFORMATION records. A rename within a
// folder is reported as two records in a row, the old name and the new; a
// move to another folder as the name removed and then added there.
const (
	fileActionAdded          = 1
	fileActionRemoved        = 2
	fileActionRenamedOldName = 4
	fileActionRenamedNewName = 5
)

// notifyParser reads FILE_NOTIFY_INFORMATION records:
//
//	0 NextEntryOffset uint32
//	4 Action          uint32
//	8 FileNameLength  uint32 (bytes)
//	12 FileName       [FileNameLength/2]uint16, relative to the root
//
// Every offset is checked against the buffer. Each record's path goes to
// add. A rename also goes to rename, if not nil: an old name followed by
// its new name, or a name removed and the same name added in another
// folder by the next record (a move). The two records may come in two
// reads: the parser keeps the last record between them.
type notifyParser struct {
	root   string
	add    func(path string, overflow bool)
	rename func(from, to string)

	last       string // the path of the last record, if it may start a rename
	lastAction uint32
}

func (np *notifyParser) parse(buf []byte) {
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
			np.record(le.Uint32(b[4:8]), filepath.Join(np.root, windows.UTF16ToString(name)))
		}
		if next <= 0 {
			return
		}
		off += next
	}
}

// record handles one record.
func (np *notifyParser) record(action uint32, path string) {
	np.add(path, false)
	if np.rename == nil {
		return
	}
	last, lastAction := np.last, np.lastAction
	np.last, np.lastAction = "", 0
	switch {
	case last != "" && lastAction == fileActionRenamedOldName && action == fileActionRenamedNewName,
		last != "" && lastAction == fileActionRemoved && action == fileActionAdded &&
			strings.EqualFold(filepath.Base(last), filepath.Base(path)) &&
			!strings.EqualFold(filepath.Dir(last), filepath.Dir(path)):
		np.rename(last, path)
	case action == fileActionRenamedOldName, action == fileActionRemoved:
		np.last, np.lastAction = path, action
	}
}

// overflowed forgets the last record: what followed it was lost.
func (np *notifyParser) overflowed() { np.last, np.lastAction = "", 0 }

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

// stripLong removes the \\?\ prefix of a path the system returned.
func stripLong(path string) string {
	switch {
	case strings.HasPrefix(path, `\\?\UNC\`):
		return `\\` + path[len(`\\?\UNC\`):]
	case strings.HasPrefix(path, `\\?\`):
		return path[len(`\\?\`):]
	}
	return path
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
