//go:build linux && !android

package sessionbus

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// timeout bounds connecting and each call: a session bus that does not
// answer counts as missing.
const timeout = 3 * time.Second

var bus struct {
	once sync.Once
	conn *dbus.Conn
	err  error
}

// connect connects once, the way Wails does (including dbus-launch when
// no address is known), and keeps the connection for later checks.
func connect() (*dbus.Conn, error) {
	bus.once.Do(func() {
		// Not dbus.WithContext: that closes the connection when the
		// context ends, and this one is kept.
		type result struct {
			conn *dbus.Conn
			err  error
		}
		done := make(chan result, 1)
		go func() {
			conn, err := dbus.ConnectSessionBus()
			done <- result{conn, err}
		}()
		select {
		case r := <-done:
			bus.conn, bus.err = r.conn, r.err
		case <-time.After(timeout):
			bus.err = errors.New("the session bus did not answer")
		}
	})
	return bus.conn, bus.err
}

// Available reports whether the session bus can be reached; the error
// says why not.
func Available() (bool, error) {
	_, err := connect()
	return err == nil, err
}

// TrayHost reports whether a StatusNotifierItem host is running now, so
// that a tray icon would be shown. It is asked each time: the user may
// start one (enable the GNOME AppIndicator extension) while Moraina runs.
func TrayHost() bool {
	conn, err := connect()
	if err != nil {
		return false
	}
	return hasOwner(conn, WatcherName)
}

func hasOwner(conn *dbus.Conn, name string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var has bool
	if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, name).Store(&has); err != nil {
		return false
	}
	return has
}
