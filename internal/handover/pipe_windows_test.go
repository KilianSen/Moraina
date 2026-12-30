package handover

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func selfSID(t *testing.T) string {
	t.Helper()
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Skip(err)
	}
	return u.User.Sid.String()
}

func testPipe(t *testing.T) string {
	t.Helper()
	return PipeName(fmt.Sprintf("com.kiliansen.moraina.test%d", time.Now().UnixNano()), CurrentSession(), selfSID(t))
}

func shortTimeouts(t *testing.T) {
	t.Helper()
	io, cw := IOTimeout, ConnectWait
	IOTimeout, ConnectWait = 300*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { IOTimeout, ConnectWait = io, cw })
}

func isSelf(pid uint32) bool { return pid == windows.GetCurrentProcessId() }

// listen starts a server on name for this user; requests go to the channel.
func listen(t *testing.T, name, sddl string) chan Request {
	t.Helper()
	got := make(chan Request, 4)
	s, err := Listen(name, testKey, sddl, func(r Request) { got <- r })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return got
}

func TestPipeHandOver(t *testing.T) {
	name := testPipe(t)
	sid := selfSID(t)
	got := listen(t, name, SDDL(sid, sid))

	// Only one listener per name: a second one (a squatter) fails.
	if s, err := Listen(name, testKey, SDDL(sid, sid), func(Request) {}); err == nil {
		s.Close()
		t.Fatal("a second listener on the same name")
	}

	req := testRequest(time.Now())
	for i := range 3 { // the next instance takes the following clients
		if err := Send(name, testKey, req, isSelf); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		select {
		case r := <-got:
			if strings.Join(r.Args, "|") != strings.Join(req.Args, "|") {
				t.Errorf("got %+v", r)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("request not handled")
		}
	}

	other := testKey
	other[5] ^= 1
	if err := Send(name, other, req, isSelf); !errors.Is(err, ErrRefused) {
		t.Errorf("other key: %v, want ErrRefused", err)
	}
	if err := Send(name, testKey, req, func(uint32) bool { return false }); !errors.Is(err, ErrUntrusted) {
		t.Errorf("untrusted listener: %v, want ErrUntrusted", err)
	}
	select {
	case r := <-got:
		t.Errorf("refused request handled: %+v", r)
	default:
	}

	// The server survives the client that left without a word.
	if err := Send(name, testKey, req, isSelf); err != nil {
		t.Fatalf("send after untrusted: %v", err)
	}
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("request after untrusted not handled")
	}
}

// A client that opens the next instance and closes it before the server
// connects it (ERROR_NO_DATA) must not stop the server.
func TestPipeQuickDisconnect(t *testing.T) {
	name := testPipe(t)
	sid := selfSID(t)
	got := listen(t, name, SDDL(sid, sid))

	p, _ := windows.UTF16PtrFromString(name)
	open := func() windows.Handle {
		h, err := windows.CreateFile(p, windows.FILE_GENERIC_READ|windows.FILE_WRITE_DATA, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	a := open() // held while served: the server makes instance B meanwhile
	time.Sleep(100 * time.Millisecond)
	_ = windows.CloseHandle(open()) // opens B before its connect and leaves
	_ = windows.CloseHandle(a)

	if err := Send(name, testKey, testRequest(time.Now()), isSelf); err != nil {
		t.Fatalf("send after quick disconnect: %v", err)
	}
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("request not handled")
	}
}

func TestPipeNoServer(t *testing.T) {
	if err := Send(testPipe(t), testKey, testRequest(time.Now()), isSelf); !errors.Is(err, ErrNoServer) {
		t.Errorf("no server: %v, want ErrNoServer", err)
	}
}

// rawClient connects to name without the protocol.
func rawClient(t *testing.T, name string) *os.File {
	t.Helper()
	p, _ := windows.UTF16PtrFromString(name)
	h, err := windows.CreateFile(p, windows.FILE_GENERIC_READ|windows.FILE_WRITE_DATA, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		t.Fatal(err)
	}
	return os.NewFile(uintptr(h), name)
}

// A client that says nothing, or announces too much, is dropped; the
// next one is served.
func TestPipeMisbehavingClients(t *testing.T) {
	shortTimeouts(t)
	name := testPipe(t)
	sid := selfSID(t)
	got := listen(t, name, SDDL(sid, sid))

	silent := rawClient(t, name)
	defer func() { _ = silent.Close() }()
	_ = silent.SetDeadline(time.Now().Add(5 * time.Second))
	var b [1]byte
	start := time.Now()
	if n, _ := silent.Read(b[:]); n != 1 || b[0] != Refused {
		t.Errorf("silent client: answer %q", b[:n])
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("silent client dropped after %v", d)
	}

	huge := rawClient(t, name)
	defer func() { _ = huge.Close() }()
	_ = huge.SetDeadline(time.Now().Add(5 * time.Second))
	head := append([]byte(magic), 0xff, 0xff, 0xff, 0xff)
	if _, err := huge.Write(head); err != nil {
		t.Fatal(err)
	}
	if n, _ := huge.Read(b[:]); n != 1 || b[0] != Refused {
		t.Errorf("huge frame: answer %q", b[:n])
	}
	_ = huge.Close()
	_ = silent.Close()

	if err := Send(name, testKey, testRequest(time.Now()), isSelf); err != nil {
		t.Fatalf("send after misbehaving clients: %v", err)
	}
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("request not handled")
	}
}

// The access list is applied: a pipe only another user may write to
// refuses this one.
func TestPipeAccessList(t *testing.T) {
	name := testPipe(t)
	sid := selfSID(t)
	sddl := fmt.Sprintf("O:%sD:P(A;;GA;;;SY)(A;;0x%x;;;S-1-5-21-1-2-3-4242)S:(ML;;NW;;;ME)", sid, clientAccess)
	listen(t, name, sddl)
	err := Send(name, testKey, testRequest(time.Now()), isSelf)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Errorf("send to another user's pipe: %v, want access denied", err)
	}
}

// The descriptor elevated instances use parses, and does not give the
// client the right to create instances of the pipe.
func TestSDDL(t *testing.T) {
	s := SDDL("BA", "S-1-5-21-1-2-3-1001")
	if _, err := windows.SecurityDescriptorFromString(s); err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	if clientAccess&windows.FILE_APPEND_DATA != 0 {
		t.Error("client may create pipe instances")
	}
	if !strings.Contains(s, "(ML;;NW;;;ME)") {
		t.Errorf("no medium label: %s", s)
	}
}

// Close returns soon even while a client dawdles, and frees the name.
func TestPipeCloseWithClient(t *testing.T) {
	name := testPipe(t)
	sid := selfSID(t)
	s, err := Listen(name, testKey, SDDL(sid, sid), func(Request) {})
	if err != nil {
		t.Fatal(err)
	}
	c := rawClient(t, name)
	defer func() { _ = c.Close() }()
	time.Sleep(50 * time.Millisecond) // being served: the server waits for its request
	start := time.Now()
	s.Close()
	if d := time.Since(start); d > closeWait+time.Second {
		t.Errorf("Close took %v", d)
	}
	_ = c.Close()
	deadline := time.Now().Add(IOTimeout + 2*time.Second)
	for {
		s2, err := Listen(name, testKey, SDDL(sid, sid), func(Request) {})
		if err == nil {
			s2.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("name still taken after Close: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// When the next instance cannot be made, the server serves the client it
// has and stops, rather than listening on INVALID_HANDLE_VALUE (failing
// every 100 ms until it is closed).
func TestPipeNextInstanceFails(t *testing.T) {
	calls := 0
	createNamedPipe = func(name *uint16, flags, pipeMode, maxInstances, outSize, inSize, timeout uint32, sa *windows.SecurityAttributes) (windows.Handle, error) {
		calls++
		if calls > 1 {
			return windows.InvalidHandle, windows.ERROR_PIPE_BUSY
		}
		return windows.CreateNamedPipe(name, flags, pipeMode, maxInstances, outSize, inSize, timeout, sa)
	}
	t.Cleanup(func() { createNamedPipe = windows.CreateNamedPipe })
	name := testPipe(t)
	sid := selfSID(t)
	got := make(chan Request, 1)
	s, err := Listen(name, testKey, SDDL(sid, sid), func(r Request) { got <- r })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := Send(name, testKey, testRequest(time.Now()), isSelf); err != nil {
		t.Fatal(err)
	}
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("request not handled")
	}
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatal("the server goes on without a pipe instance")
	}
}
