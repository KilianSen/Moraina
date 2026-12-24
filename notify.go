package main

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"moraina/internal/appenv"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// notifier shows native notifications through the Wails notifications
// service, started only when the first notification is sent: on Windows
// it registers Moraina for toasts (per-user registry entries), which should
// not happen for users who never turn alerts on. Where the service fails
// (macOS without an app bundle, Linux without a notification daemon on
// D-Bus) it falls back to osascript or notify-send.
type notifier struct {
	// onClick is called with the notification's drive ("" for none) when
	// the user clicks it.
	onClick func(path string)

	// mu guards the fields below; it is never held while waiting for the
	// main thread, which takes it when the app quits (shutdown).
	mu sync.Mutex
	// starting is closed once the service started (or failed to); nil
	// before the first notification.
	starting chan struct{}
	closed   bool // shutdown ran
	ns       *notifications.NotificationService
	err      error
	// startup replaces starting the service in tests.
	startup func() (*notifications.NotificationService, error)
}

// errQuitting is returned for notifications sent while the app quits.
var errQuitting = errors.New("the application is quitting")

// start starts the notifications service once; later callers wait for
// the first one. After shutdown it returns errQuitting.
func (n *notifier) start() (*notifications.NotificationService, error) {
	n.mu.Lock()
	if n.starting != nil {
		ch := n.starting
		n.mu.Unlock()
		<-ch
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.closed {
			return nil, errQuitting
		}
		return n.ns, n.err
	}
	ch := make(chan struct{})
	n.starting = ch
	closed := n.closed
	n.mu.Unlock()

	var ns *notifications.NotificationService
	err := errQuitting
	if !closed {
		startup := n.startup
		if startup == nil {
			startup = n.startService
		}
		ns, err = startup()
	}
	started := ns
	n.mu.Lock()
	// Shut down while starting: shutdown found no service to stop, so it
	// is stopped here rather than left running.
	late := n.closed && ns != nil
	if n.closed {
		ns, err = nil, errQuitting
	}
	n.ns, n.err = ns, err
	n.mu.Unlock()
	if late {
		stopService(started)
	}
	close(ch)
	return ns, err
}

// stopService shuts the notifications service down. On Windows its
// shutdown only writes the (unused) notification categories to the
// registry, so it is skipped there.
func stopService(ns *notifications.NotificationService) {
	if ns != nil && runtime.GOOS != "windows" {
		_ = ns.ServiceShutdown()
	}
}

// startService starts the Wails notifications service. It waits for the
// main thread.
func (n *notifier) startService() (*notifications.NotificationService, error) {
	app := application.Get()
	if app == nil {
		return nil, errors.New("the application is not running")
	}
	ns := notifications.New()
	// On Windows the toast activator is a COM class registered on the
	// main thread, whose message loop delivers the clicks.
	err := application.InvokeSyncWithError(func() error {
		return ns.ServiceStartup(app.Context(), application.ServiceOptions{})
	})
	if err != nil {
		return nil, err
	}
	ns.OnNotificationResponse(func(r notifications.NotificationResult) {
		if r.Error != nil || n.onClick == nil {
			return
		}
		path, _ := r.Response.UserInfo["path"].(string)
		n.onClick(path)
	})
	if runtime.GOOS == "darwin" {
		_, _ = ns.RequestNotificationAuthorization()
	}
	return ns, nil
}

// send shows a notification. path is the drive it is about: clicking the
// notification scans it.
func (n *notifier) send(id, title, body, path string) error {
	if serverMode {
		return errServerMode
	}
	ns, err := n.start()
	if errors.Is(err, errQuitting) {
		return err // no osascript or notify-send while the app quits
	}
	if err == nil {
		data := map[string]any{}
		if path != "" {
			data["path"] = path
		}
		err = ns.SendNotification(notifications.NotificationOptions{ID: id, Title: title, Body: body, Data: data})
		if err == nil {
			return nil
		}
	}
	if ferr := fallbackNotify(title, body); ferr != nil {
		return errors.Join(err, ferr)
	}
	return nil
}

// shutdown stops the service if it was started (see stopService); one
// still starting is stopped when it has.
func (n *notifier) shutdown() {
	n.mu.Lock()
	n.closed = true
	ns := n.ns
	n.ns = nil
	n.mu.Unlock()
	stopService(ns)
}

// fallbackNotify shows a plain notification with the system's command-line
// tools, without click handling.
func fallbackNotify(title, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
		script := "display notification " + appleScriptString(body) + " with title " + appleScriptString(title)
		//nolint:gosec // a fixed program; the script quotes our own text
		return exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script).Run()
	case "linux", "freebsd", "openbsd", "netbsd":
		//nolint:gosec // a fixed program; title and body are arguments, not a shell line
		cmd := exec.CommandContext(ctx, "notify-send", "--app-name=Moraina", "--icon=moraina", title, body)
		cmd.Env = appenv.ForChild() // not an AppImage's library paths
		return cmd.Run()
	}
	return errors.ErrUnsupported
}

// appleScriptString quotes s as an AppleScript string literal.
func appleScriptString(s string) string {
	out := []byte{'"'}
	for i := range len(s) {
		c := s[i]
		if c == '"' || c == '\\' {
			out = append(out, '\\')
		}
		out = append(out, c)
	}
	return string(append(out, '"'))
}
