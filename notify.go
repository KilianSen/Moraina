package main

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// notifier shows native notifications through the Wails notifications
// service, started only when the first notification is sent: on Windows
// it registers DiskVis for toasts (per-user registry entries), which should
// not happen for users who never turn alerts on. Where the service fails
// (macOS without an app bundle, Linux without a notification daemon on
// D-Bus) it falls back to osascript or notify-send.
type notifier struct {
	// onClick is called with the notification's drive ("" for none) when
	// the user clicks it.
	onClick func(path string)

	mu      sync.Mutex
	started bool
	ns      *notifications.NotificationService
	err     error
}

// start starts the notifications service once.
func (n *notifier) start() (*notifications.NotificationService, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.started {
		return n.ns, n.err
	}
	n.started = true
	app := application.Get()
	if app == nil {
		n.err = errors.New("the application is not running")
		return nil, n.err
	}
	ns := notifications.New()
	// On Windows the toast activator is a COM class registered on the
	// main thread, whose message loop delivers the clicks.
	n.err = application.InvokeSyncWithError(func() error {
		return ns.ServiceStartup(app.Context(), application.ServiceOptions{})
	})
	if n.err != nil {
		return nil, n.err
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
	n.ns = ns
	return ns, nil
}

// send shows a notification. path is the drive it is about: clicking the
// notification scans it.
func (n *notifier) send(id, title, body, path string) error {
	ns, err := n.start()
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

// shutdown stops the service if it was started. On Windows its shutdown
// only writes the (unused) notification categories to the registry, so it
// is skipped there.
func (n *notifier) shutdown() {
	n.mu.Lock()
	ns := n.ns
	n.mu.Unlock()
	if ns != nil && runtime.GOOS != "windows" {
		_ = ns.ServiceShutdown()
	}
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
		return exec.CommandContext(ctx, "notify-send", "--app-name=DiskVis", "--icon=diskvis", title, body).Run()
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
