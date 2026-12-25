package main

import (
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"moraina/internal/elevate"
	"moraina/internal/handover"
	"moraina/internal/snapshot"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

// A normal launch while Moraina runs as administrator for the same user
// (a "Scan with Moraina", a saved scan opened, the Start menu entry) hands
// its command line to the elevated instance instead of starting a second
// one with a second tray icon. Wails' hand-over is a window message,
// which Windows' message filter (UIPI) drops between a normal and an
// elevated process. Letting the message through
// (ChangeWindowMessageFilterEx) would open Wails' unbounded WM_COPYDATA
// handler, on the UI thread, to every process of the session down to
// sandboxed ones; a named pipe has an access list instead: only the
// launching user may connect (and no process below medium integrity), it
// may not listen under the same name, every request is sealed with a key
// from the user's secret and size-capped, and the launch checks that the
// listener is this program before it says anything.
//
// The elevated instance listens only when it runs as the user who
// launched it: run with another account's credentials it uses a private
// config folder, so its key differs and no request would open; a normal
// launch then starts a second instance, as before. That is on purpose,
// not only a matter of the key (which the launching instance could pass
// on the command line, with an access-list entry on this process so that
// the launch's ownProcess check can see it): every process of the
// launching user can derive the key, and the pipe cannot tell Explorer's
// "Scan with Moraina" from any other program of that user. Run as the
// same user, that crosses no security boundary (Windows does not treat
// elevation of one's own account as one). Run as another (administrator)
// account, it would let any program of a standard user make an
// administrator's process scan folders the user may not read and show
// them, or parse a .moraina file the program crafted: a way across the
// boundary the credentials prompt guards. A safe version would ask in the
// elevated window before acting on each hand-over.

// handoverPurpose names the key requests are sealed with.
const handoverPurpose = "elevated-handover"

// handoverSrv is the pipe an elevated instance listens on.
var handoverSrv struct {
	mu  sync.Mutex
	srv *handover.Server
}

// handoverPipe is the pipe name for the user sid in this session.
func handoverPipe(sid string) string {
	return handover.PipeName(instanceID(false), handover.CurrentSession(), sid)
}

// handOverToElevated hands this launch to an elevated Moraina of this
// user and reports whether it took it (then this one exits). A normal
// instance comes first: if one runs, Wails' own hand-over goes to it.
func handOverToElevated() bool {
	if elevate.IsElevated() || normalInstanceRunning(instanceID(false)) {
		return false
	}
	sid := elevate.CurrentUser()
	key, ok := snapshot.DeriveKey(handoverPurpose)
	if sid == "" || !ok {
		return false
	}
	wd, _ := os.Getwd()
	req := handover.Request{Args: os.Args, WorkingDir: wd, Time: time.Now().UnixMilli()}
	if err := handover.Send(handoverPipe(sid), key, req, ownProcess); err != nil {
		if !errors.Is(err, handover.ErrNoServer) {
			log.Printf("hand-over to the elevated Moraina: %v", err)
		}
		return false
	}
	return true
}

// normalInstanceRunning reports whether the single instance lock id is
// taken (Wails' mutex exists, or one we may not open).
func normalInstanceRunning(id string) bool {
	name, err := windows.UTF16PtrFromString("wails-app-" + id + "-sim")
	if err != nil {
		return false
	}
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err != nil {
		return !errors.Is(err, windows.ERROR_FILE_NOT_FOUND)
	}
	_ = windows.CloseHandle(h)
	return true
}

// startHandover listens for normal launches' hand-overs, in an elevated
// instance that runs as the user who launched it.
func (s *IntegrationService) startHandover() {
	if !elevate.IsElevated() || elevate.ForeignUser() {
		return
	}
	sid := elevate.ActingUser()
	key, ok := snapshot.DeriveKey(handoverPurpose)
	if sid == "" || !ok {
		return
	}
	// Owned and fully controlled by Administrators, which the user's
	// normal processes are not (their token only denies the group).
	srv, err := handover.Listen(handoverPipe(sid), key, handover.SDDL("BA", sid), func(r handover.Request) {
		s.secondInstance(application.SecondInstanceData{Args: r.Args, WorkingDir: r.WorkingDir})
	})
	if err != nil {
		log.Printf("hand-over pipe not created (normal launches start a second instance): %v", err)
		return
	}
	handoverSrv.mu.Lock()
	handoverSrv.srv = srv
	handoverSrv.mu.Unlock()
}

// stopHandover stops listening.
func (*IntegrationService) stopHandover() {
	handoverSrv.mu.Lock()
	srv := handoverSrv.srv
	handoverSrv.srv = nil
	handoverSrv.mu.Unlock()
	if srv != nil {
		srv.Close()
	}
}
