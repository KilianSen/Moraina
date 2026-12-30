package handover

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Timeouts of the pipe: a client that connects and says nothing (or reads
// nothing) is dropped after IOTimeout; a launch waits at most ConnectWait
// for a busy pipe and IOTimeout for the answer.
var (
	IOTimeout   = 5 * time.Second
	ConnectWait = 2 * time.Second
)

// ErrNoServer is returned by Send when no instance listens on the pipe.
var ErrNoServer = errors.New("no Moraina listens for hand-overs")

// ErrUntrusted is returned by Send when the process listening on the pipe
// is not Moraina.
var ErrUntrusted = errors.New("the hand-over pipe is not Moraina's")

// ErrRefused is returned by Send when the instance refused the request
// (another key: another user's or configuration's Moraina).
var ErrRefused = errors.New("the elevated Moraina refused the hand-over")

// PipeName is the hand-over pipe of the Moraina instances with the single
// instance ID base, for the user sid in the Windows session session: pipe
// names are global, so both are part of it.
func PipeName(base string, session uint32, sid string) string {
	return `\\.\pipe\` + base + ".handover-" + strconv.FormatUint(uint64(session), 10) + "-" + sid
}

// CurrentSession is the Windows session this process runs in.
func CurrentSession() uint32 {
	var s uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &s); err != nil {
		return 0
	}
	return s
}

// clientAccess is what the user handing over may do with the pipe: read
// and write, but not FILE_CREATE_PIPE_INSTANCE (FILE_APPEND_DATA, part of
// FILE_GENERIC_WRITE), which would let it listen under the same name.
const clientAccess = windows.FILE_GENERIC_READ | windows.FILE_WRITE_DATA | windows.FILE_WRITE_EA | windows.FILE_WRITE_ATTRIBUTES

// SDDL is the security descriptor of a pipe that owner (an SDDL account,
// e.g. "BA", or a SID) owns and fully controls, and that the user with
// the SID client may connect to. Its integrity label is medium: a normal
// process of the user may write to it, a sandboxed (low integrity) one
// may not.
func SDDL(owner, client string) string {
	return fmt.Sprintf("O:%sD:P(A;;GA;;;%s)(A;;0x%x;;;%s)S:(ML;;NW;;;ME)", owner, owner, clientAccess, client)
}

// Server listens on a hand-over pipe.
type Server struct {
	name    string
	key     [32]byte
	sa      *windows.SecurityAttributes
	handle  func(Request)
	stop    windows.Handle
	conn    windows.Handle // event of the pending connect
	ov      *windows.Overlapped
	done    chan struct{}
	closing sync.Once

	// mu guards exited: serve has stopped and closed the events.
	mu     sync.Mutex
	exited bool
}

// closeWait bounds how long Close waits for a client being served.
const closeWait = time.Second

// Listen creates the pipe name with the security descriptor sddl and
// calls handle, on a goroutine of its own, with each request that opens
// with key. It fails if the name exists already (another process got it
// first: then nobody gets the hand-overs, rather than a stranger).
func Listen(name string, key [32]byte, sddl string, handle func(Request)) (*Server, error) {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, err
	}
	s := &Server{
		name: name, key: key, handle: handle, done: make(chan struct{}),
		sa: &windows.SecurityAttributes{SecurityDescriptor: sd}, ov: new(windows.Overlapped),
	}
	s.sa.Length = uint32(unsafe.Sizeof(*s.sa))
	first, err := s.create(true)
	if err != nil {
		return nil, err
	}
	if s.stop, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		_ = windows.CloseHandle(first)
		return nil, err
	}
	if s.conn, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		_ = windows.CloseHandle(first)
		_ = windows.CloseHandle(s.stop)
		return nil, err
	}
	s.ov.HEvent = s.conn
	go s.serve(first)
	return s, nil
}

// Close stops listening. It waits for a client being served at most
// closeWait (Moraina is quitting: a client that dawdles must not hold
// it up); the pipe goes once that client is done.
func (s *Server) Close() {
	s.closing.Do(func() {
		s.mu.Lock()
		if !s.exited {
			_ = windows.SetEvent(s.stop)
		}
		s.mu.Unlock()
		select {
		case <-s.done:
		case <-time.After(closeWait):
		}
	})
}

// stopped reports whether Close was called.
func (s *Server) stopped() bool {
	ev, err := windows.WaitForSingleObject(s.stop, 0)
	return err == nil && ev == windows.WAIT_OBJECT_0
}

// create makes an instance of the pipe; first: the first one, which fails
// if the name exists. It returns 0 with the error if it fails.
func (s *Server) create(first bool) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(s.name)
	if err != nil {
		return 0, err
	}
	flags := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if first {
		flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	// Two instances: the next one is made while a client is served, so
	// that the name is never free for another process to take.
	h, err := createNamedPipe(name, flags,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		2, 512, 64<<10, 0, s.sa)
	if err != nil {
		// CreateNamedPipe returns INVALID_HANDLE_VALUE, not 0: serve would
		// go on listening on it, failing every 100 ms.
		return 0, err
	}
	return h, nil
}

// createNamedPipe is windows.CreateNamedPipe (a test replaces it).
var createNamedPipe = windows.CreateNamedPipe

func (s *Server) serve(h windows.Handle) {
	defer func() {
		s.mu.Lock()
		s.exited = true
		_ = windows.CloseHandle(s.stop)
		_ = windows.CloseHandle(s.conn)
		s.mu.Unlock()
		close(s.done)
	}()
	for {
		if !s.connect(h) || s.stopped() {
			_ = windows.CloseHandle(h)
			return
		}
		// Without a next instance the server stops after this client.
		next, err := s.create(false)
		if err != nil {
			log.Printf("hand-over pipe: %v", err)
		}
		s.serveConn(h)
		if next == 0 {
			return
		}
		h = next
	}
}

// connect waits for a client on h; false if the server stops first. A
// client that came and went before the connect (ERROR_NO_DATA), or a
// connect that failed, is dropped and the next one awaited on the same
// instance: serve must not stop listening, or the next launch would start
// a second instance.
func (s *Server) connect(h windows.Handle) bool {
	for !s.stopped() {
		ok, err := s.connectOnce(h)
		if ok {
			return true
		}
		if err == nil {
			return false // stopped
		}
		if !errors.Is(err, windows.ERROR_NO_DATA) {
			log.Printf("hand-over pipe: %v", err)
			// Do not spin on an error that persists.
			if ev, _ := windows.WaitForSingleObject(s.stop, 100); ev == windows.WAIT_OBJECT_0 {
				return false
			}
		}
		_ = windows.DisconnectNamedPipe(h)
	}
	return false
}

// connectOnce waits for one client on h: true when one is connected,
// false and nil when the server stops first, false and the error when the
// connect fails.
func (s *Server) connectOnce(h windows.Handle) (bool, error) {
	_ = windows.ResetEvent(s.conn)
	err := windows.ConnectNamedPipe(h, s.ov)
	switch {
	case err == nil, errors.Is(err, windows.ERROR_PIPE_CONNECTED):
		return true, nil
	case !errors.Is(err, windows.ERROR_IO_PENDING):
		return false, err
	}
	ev, err := windows.WaitForMultipleObjects([]windows.Handle{s.conn, s.stop}, false, windows.INFINITE)
	var n uint32
	if err == nil && ev == windows.WAIT_OBJECT_0 {
		if err := windows.GetOverlappedResult(h, s.ov, &n, false); err != nil {
			return false, err
		}
		return true, nil
	}
	_ = windows.CancelIoEx(h, s.ov)
	_ = windows.GetOverlappedResult(h, s.ov, &n, true)
	if err != nil {
		return false, err
	}
	return false, nil
}

// serveConn reads one request from the connected instance h, answers it
// and closes h.
func (s *Server) serveConn(h windows.Handle) {
	// The connect is done: from here the runtime's poller does the I/O,
	// with deadlines.
	f := os.NewFile(uintptr(h), s.name)
	defer func() { _ = f.Close() }()
	_ = f.SetDeadline(time.Now().Add(IOTimeout))
	req, err := Decode(f, s.key, s.name, time.Now())
	answer := Accepted
	if err != nil {
		log.Printf("hand-over refused: %v", err)
		answer = Refused
	}
	// A fresh deadline for the answer: the read's may have run out.
	_ = f.SetDeadline(time.Now().Add(IOTimeout))
	if _, werr := f.Write([]byte{answer}); werr == nil {
		// Wait for the client to read the answer and hang up, so that
		// closing does not discard it.
		var b [1]byte
		_, _ = f.Read(b[:])
	}
	if err == nil {
		go s.handle(req)
	}
}

// Send hands req over on the pipe name, sealed with key, if trust accepts
// the process listening on it (its process ID). ErrNoServer: nobody
// listens.
func Send(name string, key [32]byte, req Request, trust func(pid uint32) bool) error {
	frame, err := Encode(key, name, req)
	if err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(ConnectWait)
	var h windows.Handle
	for {
		// Identification only: the listener may learn who connects, not
		// act as them.
		h, err = windows.CreateFile(p, windows.FILE_GENERIC_READ|windows.FILE_WRITE_DATA, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			break
		}
		if errors.Is(err, windows.ERROR_PIPE_BUSY) && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return ErrNoServer
		}
		return err
	}
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(h, &pid); err != nil || !trust(pid) {
		_ = windows.CloseHandle(h)
		return ErrUntrusted
	}
	// The elevated window may come to the front.
	allowSetForegroundWindow(pid)
	f := os.NewFile(uintptr(h), name)
	defer func() { _ = f.Close() }()
	_ = f.SetDeadline(time.Now().Add(IOTimeout))
	if _, err := f.Write(frame); err != nil {
		return err
	}
	var b [1]byte
	if _, err := io.ReadFull(f, b[:]); err != nil {
		return err
	}
	if b[0] != Accepted {
		return ErrRefused
	}
	return nil
}

var procAllowSetForegroundWindow = windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow")

func allowSetForegroundWindow(pid uint32) {
	if procAllowSetForegroundWindow.Find() == nil {
		_, _, _ = procAllowSetForegroundWindow.Call(uintptr(pid))
	}
}
