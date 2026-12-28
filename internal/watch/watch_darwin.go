package watch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// FSEvents reports changes below a folder for the whole tree with one
// stream. It is called through purego, so that this builds without cgo
// like the rest of Moraina's macOS code. The stream delivers on a serial
// dispatch queue of its own: no run loop is needed.

const (
	kCFStringEncodingUTF8 = 0x08000100
	eventIDSinceNow       = ^uint64(0)
	// FSEventStreamCreateFlags: report files (not only folders), deliver
	// without waiting for the latency to pass after a quiet period, and
	// tell when the root itself goes away.
	flagNoDefer    = 0x02
	flagWatchRoot  = 0x04
	flagFileEvents = 0x10
	// FSEventStreamEventFlags.
	evMustScanSubDirs = 0x01
	evUserDropped     = 0x02
	evKernelDropped   = 0x04
	evRootChanged     = 0x20
	evItemRenamed     = 0x800
	// latency is how long FSEvents collects changes before delivering
	// them, in seconds. The consumer waits for quiet anyway.
	latency = 0.3
)

// fsevents holds the functions, loaded once.
var fsevents struct {
	once sync.Once
	err  error

	cfStringCreate func(alloc uintptr, s string, enc uint32) uintptr
	cfArrayCreate  func(alloc uintptr, values *uintptr, n int, callbacks uintptr) uintptr
	cfRelease      func(uintptr)
	arrayCallbacks uintptr // &kCFTypeArrayCallBacks

	streamCreate   func(alloc, cb uintptr, ctx *streamContext, paths uintptr, since uint64, latency float64, flags uint32) uintptr
	streamSetQueue func(stream, queue uintptr)
	streamStart    func(stream uintptr) bool
	streamStop     func(stream uintptr)
	streamInval    func(stream uintptr)
	streamRelease  func(stream uintptr)
	queueCreate    func(label string, attr uintptr) uintptr
	queueRelease   func(uintptr)

	callback uintptr // the one C callback; streams are told apart by info
}

// streamContext is FSEventStreamContext; FSEventStreamCreate copies it.
type streamContext struct {
	_    int // version: 0
	info uintptr
	_    [3]uintptr // retain, release, copyDescription: none
}

// streams maps the info of each stream to its watcher.
var streams struct {
	sync.Mutex
	next uintptr
	m    map[uintptr]*stream
}

// stream is what the callback needs of one watch.
type stream struct {
	w *Watcher
	// real is the root with links resolved, as FSEvents reports paths
	// (/private/tmp for /tmp); they are mapped back to the root.
	real string
	// fd is the root, open for events only (O_EVTONLY does not keep its
	// volume from being ejected): where it went when it is renamed or
	// moved. -1 if it could not be opened.
	fd int
}

// rootChanged returns why the watch stops when FSEvents reports that the
// root itself went away: ErrMoved with where it is now if it was renamed
// or moved on its volume.
func (s *stream) rootChanged() error {
	if s.fd >= 0 {
		var st unix.Stat_t
		if now, ok := pathOf(s.fd); ok && now != s.real && unix.Lstat(now, &st) == nil {
			if inTrash(now) {
				return fmt.Errorf("%w to the Trash", ErrMoved)
			}
			// As the root was given: /var/..., not /private/var/...
			if alt, ok := strings.CutPrefix(now, "/private"); ok && strings.HasPrefix(alt, "/") &&
				strings.HasPrefix(s.real, "/private/") && !strings.HasPrefix(s.w.root, "/private/") {
				now = alt
			}
			return fmt.Errorf("%w (to %s); scan it again there", ErrMoved, now)
		}
	}
	return errors.New("the folder was deleted or moved")
}

// pathOf returns the path of the open file fd now (fcntl F_GETPATH).
func pathOf(fd int) (string, bool) {
	var buf [unix.PathMax / 8]uint64 // aligned for the pointer below
	// F_GETPATH writes the path into a MAXPATHLEN buffer its argument
	// points at; FcntlFstore passes its argument as a pointer.
	if err := unix.FcntlFstore(uintptr(fd), unix.F_GETPATH, (*unix.Fstore_t)(unsafe.Pointer(&buf[0]))); err != nil { //nolint:gosec // G103: the kernel writes at most PathMax bytes
		return "", false
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), unix.PathMax) //nolint:gosec // G103: the same buffer as bytes
	return unix.ByteSliceToString(b), true
}

// inTrash reports whether path is in a Trash: ~/.Trash, or .Trashes at
// the top of another volume.
func inTrash(path string) bool {
	for dir := filepath.Dir(path); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if b := filepath.Base(dir); b == ".Trash" || b == ".Trashes" {
			return true
		}
	}
	return false
}

// path maps a path FSEvents reported to one below the watched root.
func (s *stream) path(p string) string {
	p = filepath.Clean(p)
	if s.real != s.w.root {
		if p == s.real {
			return s.w.root
		}
		if rest, ok := strings.CutPrefix(p, s.real+"/"); ok {
			return filepath.Join(s.w.root, rest)
		}
	}
	return p
}

func loadFSEvents() error {
	f := &fsevents
	f.once.Do(func() {
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			f.err = err
			return
		}
		cs, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			f.err = err
			return
		}
		sys, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			f.err = err
			return
		}
		if f.arrayCallbacks, err = purego.Dlsym(cf, "kCFTypeArrayCallBacks"); err != nil {
			f.err = err
			return
		}
		purego.RegisterLibFunc(&f.cfStringCreate, cf, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&f.cfArrayCreate, cf, "CFArrayCreate")
		purego.RegisterLibFunc(&f.cfRelease, cf, "CFRelease")
		purego.RegisterLibFunc(&f.streamCreate, cs, "FSEventStreamCreate")
		purego.RegisterLibFunc(&f.streamSetQueue, cs, "FSEventStreamSetDispatchQueue")
		purego.RegisterLibFunc(&f.streamStart, cs, "FSEventStreamStart")
		purego.RegisterLibFunc(&f.streamStop, cs, "FSEventStreamStop")
		purego.RegisterLibFunc(&f.streamInval, cs, "FSEventStreamInvalidate")
		purego.RegisterLibFunc(&f.streamRelease, cs, "FSEventStreamRelease")
		purego.RegisterLibFunc(&f.queueCreate, sys, "dispatch_queue_create")
		purego.RegisterLibFunc(&f.queueRelease, sys, "dispatch_release")
		f.callback = purego.NewCallback(onEvents)
	})
	return f.err
}

// onEvents is the FSEventStreamCallback:
//
//	void cb(ConstFSEventStreamRef stream, void *info, size_t numEvents,
//	        void *eventPaths, const FSEventStreamEventFlags flags[],
//	        const FSEventStreamEventId ids[])
//
// Without kFSEventStreamCreateFlagUseCFTypes, eventPaths is a char**.
func onEvents(_, info, n uintptr, paths, flags, ids unsafe.Pointer) {
	streams.Lock()
	s := streams.m[info]
	streams.Unlock()
	if s == nil || n == 0 {
		return
	}
	w := s.w
	ps := unsafe.Slice((**byte)(paths), n)  //nolint:gosec // G103: FSEvents passes n paths (char**)
	fs := unsafe.Slice((*uint32)(flags), n) //nolint:gosec // G103: and n flags
	es := unsafe.Slice((*uint64)(ids), n)   //nolint:gosec // G103: and n event IDs
	for i := range ps {
		path := s.path(unix.BytePtrToString(ps[i]))
		f := fs[i]
		switch {
		case f&evRootChanged != 0:
			w.fail(s.rootChanged())
			w.add(w.root, true) // wakes the consumer, which finds the watcher done
			go func() { _ = w.Close() }()
			return
		case f&(evUserDropped|evKernelDropped) != 0:
			w.add(w.root, true)
		case f&evMustScanSubDirs != 0:
			w.add(path, true)
		default:
			w.add(path, false)
			if from, ok := renamedFrom(s, ps, fs, es, i, path); ok {
				w.renamed(from, path)
			}
		}
	}
}

// renamedFrom pairs the event i, at path, with the one before it as the
// two halves of a rename: FSEvents flags both paths as renamed, with
// consecutive event IDs, and does not say which is which. The old path
// is the one that no longer exists. It is a guess, used only to keep a
// renamed folder's place in the view.
//
// Event IDs count the changes of the whole system: two renames (a file
// moved out, another moved in) are at least 3 apart, as each takes two
// IDs, so they are not taken for one. A rename that changes only the
// case of a name (APFS, macOS 27) takes 2 apart.
func renamedFrom(s *stream, ps []*byte, fs []uint32, es []uint64, i int, path string) (string, bool) {
	if i == 0 || fs[i]&evItemRenamed == 0 || fs[i-1]&evItemRenamed == 0 || es[i] <= es[i-1] || es[i]-es[i-1] > 2 {
		return "", false
	}
	from := s.path(unix.BytePtrToString(ps[i-1]))
	if from == path {
		return "", false
	}
	if strings.EqualFold(from, path) {
		return from, caseRenamed(from, path)
	}
	if es[i] != es[i-1]+1 {
		return "", false
	}
	var st unix.Stat_t
	if unix.Lstat(from, &st) == nil || unix.Lstat(path, &st) != nil {
		return "", false
	}
	return from, true
}

// caseRenamed reports whether from was renamed to path, a name that
// differs only in case. On a case-insensitive volume (the default on
// macOS) both paths exist, so the folder's listing tells: it has the new
// name and not the old one.
func caseRenamed(from, path string) bool {
	dir := filepath.Dir(path)
	if !strings.EqualFold(filepath.Dir(from), dir) {
		return false
	}
	f, err := os.Open(dir) //nolint:gosec // G304: the watched folder FSEvents reported a rename in
	if err != nil {
		return false
	}
	names, err := f.Readdirnames(-1)
	_ = f.Close()
	if err != nil {
		return false
	}
	return slices.Contains(names, filepath.Base(path)) && !slices.Contains(names, filepath.Base(from))
}

func start(w *Watcher, _ Options) error {
	var st unix.Statfs_t
	if err := unix.Statfs(w.root, &st); err != nil {
		return unavailable(fmt.Sprintf("the folder cannot be read: %v", err))
	}
	if st.Flags&unix.MNT_LOCAL == 0 {
		return unavailable("the folder is on a network volume, which does not report changes made elsewhere")
	}
	if err := loadFSEvents(); err != nil {
		return unavailable(fmt.Sprintf("FSEvents could not be loaded: %v", err))
	}
	f := &fsevents
	resolved, err := filepath.EvalSymlinks(w.root)
	if err != nil {
		resolved = w.root
	}

	streams.Lock()
	if streams.m == nil {
		streams.m = map[uintptr]*stream{}
	}
	streams.next++
	info := streams.next
	fd, err := unix.Open(w.root, unix.O_EVTONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		fd = -1
	}
	streams.m[info] = &stream{w: w, real: resolved, fd: fd}
	streams.Unlock()
	forget := func() {
		streams.Lock()
		delete(streams.m, info)
		streams.Unlock()
		if fd >= 0 {
			_ = unix.Close(fd)
		}
	}

	str := f.cfStringCreate(0, w.root, kCFStringEncodingUTF8)
	if str == 0 {
		forget()
		return unavailable("the folder's path cannot be passed to FSEvents")
	}
	arr := f.cfArrayCreate(0, &str, 1, f.arrayCallbacks)
	f.cfRelease(str) // the array retains it
	if arr == 0 {
		forget()
		return unavailable("the folder's path cannot be passed to FSEvents")
	}
	ctx := streamContext{info: info}
	ref := f.streamCreate(0, f.callback, &ctx, arr, eventIDSinceNow, latency, flagNoDefer|flagWatchRoot|flagFileEvents)
	f.cfRelease(arr)
	if ref == 0 {
		forget()
		return unavailable("FSEvents refused to watch the folder")
	}
	queue := f.queueCreate("moraina.watch", 0)
	f.streamSetQueue(ref, queue)
	// Ready to stop before the stream starts: its first event may be that
	// the root went away, and the callback then closes the watcher.
	stopped := make(chan struct{})
	var once sync.Once
	w.stop = func() { once.Do(func() { close(stopped) }) }
	started := make(chan bool, 1)
	w.run(func() {
		if <-started {
			<-stopped
			f.streamStop(ref)
		}
		// Invalidate before release: no callback runs after
		// FSEventStreamInvalidate returns.
		f.streamInval(ref)
		f.streamRelease(ref)
		f.queueRelease(queue)
		forget()
	})
	if !f.streamStart(ref) {
		started <- false
		w.wait.Wait()
		return unavailable("FSEvents could not start watching the folder")
	}
	started <- true
	return nil
}
