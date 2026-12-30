package app

import (
	"fmt"
	"runtime"
	"strings"

	"moraina/internal/settings"
	"moraina/internal/volumes"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// TrayIcons are the tray icon images, embedded by the moraina command: the
// glyphs in build/tray are drawn on the pixel grid, build/trayicon.png is
// the app icon at 64 px (see build/Taskfile.yml generate:icons). Each
// platform gets what its tray expects.
type TrayIcons struct {
	// MacTemplate (macOS) is a template image (black and alpha) the menu
	// bar tints for light and dark bars. Wails sizes it to the bar's
	// thickness (22 pt), so it is 44 px with a 16 pt glyph: a block rising
	// from a treemap slab.
	MacTemplate []byte
	// WindowsLight and WindowsDark (Windows) are the same glyph in dark ink
	// for a light taskbar and light ink for a dark one; Wails switches them
	// with the system theme. Each .ico holds 16, 20, 24 and 32 px, and
	// Windows takes the size its DPI needs.
	WindowsLight, WindowsDark []byte
	// Color (Linux) is the colour app icon, as the panel's colour is
	// unknown and Wails has no dark-panel variant there.
	Color []byte
}

// trayIcons are the images Run was given.
var trayIcons TrayIcons

// trayIcon is the icon in the notification area (menu bar on macOS). Its
// menu lists the drives with their free space, each a click away from a
// scan, and opens or quits Moraina.
type trayIcon struct {
	t   *application.SystemTray
	svc *IntegrationService
}

// newTrayIcon shows the tray icon. Call it without holding svc.mu: it
// waits for the main thread.
func newTrayIcon(app *application.App, svc *IntegrationService) *trayIcon {
	t := app.SystemTray.New()
	ti := &trayIcon{t: t, svc: svc}
	switch runtime.GOOS {
	case "darwin":
		t.SetTemplateIcon(trayIcons.MacTemplate)
	case "windows":
		t.SetIcon(trayIcons.WindowsLight)
		t.SetDarkModeIcon(trayIcons.WindowsDark)
	default:
		t.SetIcon(trayIcons.Color)
	}
	t.SetTooltip("Moraina")
	// macOS opens the menu on a click, as menu bar items do; elsewhere a
	// click opens the window and a right-click the menu.
	if runtime.GOOS != "darwin" {
		t.OnClick(svc.showWindow)
	}
	t.SetMenu(ti.menu(nil, settings.UnitsBinary, settings.Integration{}))
	return ti
}

// destroy removes the icon.
func (ti *trayIcon) destroy() { ti.t.Destroy() }

// update shows the drives' current free space.
func (ti *trayIcon) update(vols []volumes.Volume, units settings.Units, in settings.Integration) {
	ti.t.SetMenu(ti.menu(vols, units, in))
	ti.t.SetTooltip(trayTooltip(vols, units))
}

// menu builds the tray menu.
func (ti *trayIcon) menu(vols []volumes.Volume, units settings.Units, in settings.Integration) *application.Menu {
	m := application.NewMenu()
	m.Add("Open Moraina").OnClick(func(*application.Context) { ti.svc.showWindow() })
	m.AddSeparator()
	if vols == nil {
		m.Add("Reading drives…").SetEnabled(false)
	}
	for _, v := range vols {
		item := m.Add(trayItemLabel(v, units, in))
		if !v.Available {
			item.SetEnabled(false)
			continue
		}
		path := v.Path
		item.SetTooltip("Scan " + path)
		item.OnClick(func(*application.Context) {
			ti.svc.showWindow()
			ti.svc.emitLaunch(LaunchRequest{ScanPath: path})
		})
	}
	m.AddSeparator()
	m.Add("Quit Moraina").OnClick(func(*application.Context) { ti.svc.quit() })
	return m
}

// trayItemLabel is a drive's entry: "Scan Local Disk (C:) — 120 GB free of
// 931 GB", marked when it is low on space.
func trayItemLabel(v volumes.Volume, units settings.Units, in settings.Integration) string {
	name := driveName(v)
	if !v.Available {
		reason := v.Reason
		if reason == "" {
			reason = "unavailable"
		}
		return name + " — " + reason
	}
	label := fmt.Sprintf("Scan %s — %s free of %s", name, formatSize(v.Free, units), formatSize(v.Total, units))
	if in.Alerts {
		if limit := thresholdFor(in, v.Path).Limit(v.Total); limit > 0 && v.Free < limit {
			label += " (low)"
		}
	}
	return label
}

// trayTooltip lists the free space of the first drives (Windows cuts
// tooltips at 127 characters).
func trayTooltip(vols []volumes.Volume, units settings.Units) string {
	var b strings.Builder
	b.WriteString("Moraina")
	for _, v := range vols {
		if !v.Available {
			continue
		}
		line := fmt.Sprintf("\n%s %s free", shortDrive(v.Path), formatSize(v.Free, units))
		if b.Len()+len(line) > 127 {
			break
		}
		b.WriteString(line)
	}
	return b.String()
}

// driveName is how a drive is named: "Local Disk (C:)" on Windows,
// "Label (/mount)" elsewhere.
func driveName(v volumes.Volume) string {
	short := shortDrive(v.Path)
	if v.Label == "" || v.Label == v.Path {
		return short
	}
	return v.Label + " (" + short + ")"
}

// shortDrive is a drive path without the trailing backslash of a Windows
// drive root.
func shortDrive(p string) string {
	if runtime.GOOS == "windows" && len(p) == 3 && p[1] == ':' {
		return p[:2]
	}
	return p
}

// formatSize formats a byte count in the user's units, as the frontend
// does: "931 GB", "12.5 GB", "512 MB" (binary units are labelled GiB, MiB).
func formatSize(n int64, units settings.Units) string {
	base, names := 1024.0, []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	if units == settings.UnitsDecimal {
		base, names = 1000.0, []string{"B", "kB", "MB", "GB", "TB", "PB", "EB"}
	}
	v := float64(n)
	i := 0
	for v >= base && i < len(names)-1 {
		v /= base
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%d %s", n, names[0])
	case v < 10:
		return fmt.Sprintf("%.1f %s", v, names[i])
	}
	return fmt.Sprintf("%.0f %s", v, names[i])
}
