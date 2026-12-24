// Package sessionbus tells whether the Linux desktop offers what Moraina
// relies on over the D-Bus session bus: the bus itself (Wails' single
// instance lock needs it) and a StatusNotifierItem host (Wails' tray icon
// needs one, or it never shows). Minimal window managers, sudo or pkexec
// and some SSH or X forwarding setups have no session bus; vanilla GNOME
// has no tray host without the AppIndicator extension.
//
// On other systems both are always available.
package sessionbus

// WatcherName is the bus name of the StatusNotifierItem host that tray
// icons register with.
const WatcherName = "org.kde.StatusNotifierWatcher"
