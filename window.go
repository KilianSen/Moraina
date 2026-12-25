package main

import (
	"net/url"
	"runtime"
	"sync"
	"time"

	"moraina/internal/settings"
	"moraina/internal/winstate"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// The main window's default and minimum size.
var (
	defaultBounds = winstate.Rect{Width: 1400, Height: 860}
	minBounds     = winstate.Rect{Width: 900, Height: 560}
)

// saveDelay is how long the window has to stay put before its new place is
// written, so dragging it around does not write the file on every pixel.
const saveDelay = 750 * time.Millisecond

// windowStart says how the main window opens, and who learns of it.
type windowStart struct {
	// Hidden: started for the tray (--tray); the window shows when the
	// tray icon is clicked.
	Hidden bool
	// Minimised: started with --tray but without a tray icon.
	Minimised bool
	// Created is called with the window once it exists; maximise says it
	// is hidden but goes back maximised when shown.
	Created func(w *application.WebviewWindow, maximise bool)
}

// openMainWindow creates the main window once the application has started
// (only then are the screens known everywhere), where it was last time.
func openMainWindow(app *application.App, theme settings.Theme, start windowStart) {
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		p := newPlacement(app)
		screens := app.Screen.GetAll()
		bounds := p.initial(screens)
		opts := windowOptions(bounds)
		opts.Windows.Theme = windowTheme(theme)
		// Wails applies a start state before the position, which would move
		// the maximised window off its screen: open it hidden at its normal
		// place, then maximise and show it. (The window exists once
		// NewWithOptions returns, the application running.)
		opts.Hidden = p.state.Maximised || start.Hidden
		if start.Minimised && !opts.Hidden {
			opts.StartState = application.WindowStateMinimised
		}
		if runtime.GOOS == "linux" {
			// Without a screen, Linux reads X and Y relative to the screen
			// the window happens to be on; with one, relative to its work area.
			for _, s := range screens {
				wa := s.WorkArea
				if bounds.X >= wa.X && bounds.X < wa.X+wa.Width && bounds.Y >= wa.Y && bounds.Y < wa.Y+wa.Height {
					opts.Screen = s
					opts.X -= wa.X
					opts.Y -= wa.Y
					break
				}
			}
		}
		w := app.Window.NewWithOptions(opts)
		watchDrops(w)
		if opts.Hidden && !start.Hidden {
			w.Maximise()
			w.Show()
		}
		p.track(w)
		if start.Created != nil {
			start.Created(w, start.Hidden && p.state.Maximised)
		}
	})
}

// windowOptions returns the main window's options, the window opening at
// bounds (absolute, device-independent pixels).
//
// The app draws its own title bar: on Windows the window is frameless (DWM
// keeps the resize border, Aero snap, the shadow and Windows 11's rounded
// corners) with the caption buttons drawn by the frontend; WebView2
// composition hosting lets them report themselves as real caption buttons,
// so hovering maximise shows the Windows 11 snap layouts. On macOS the title
// bar is transparent with the native traffic lights over the toolbar: a
// unified toolbar, which places them the same on every macOS version (the
// automatic style leaves that to the system); the frontend's title bar has
// its height and leaves them room (lib/window.ts). On
// Linux the window keeps its native decorations: frameless GTK windows lose
// the compositor's shadow and, on Wayland, interactive resizing and the
// window manager's own buttons and gestures, which users there expect.
func windowOptions(bounds winstate.Rect) application.WebviewWindowOptions {
	opts := application.WebviewWindowOptions{
		Title:           "Moraina",
		X:               bounds.X,
		Y:               bounds.Y,
		Width:           bounds.Width,
		Height:          bounds.Height,
		InitialPosition: application.WindowXY,
		MinWidth:        minBounds.Width,
		MinHeight:       minBounds.Height,
		Mac: application.MacWindow{
			Backdrop: application.MacBackdropTranslucent,
			TitleBar: application.MacTitleBarHiddenInsetUnified,
		},
		BackgroundColour: application.NewRGB(113, 113, 122),
		// Saved scans (and folders) can be dropped onto the window.
		EnableFileDrop: true,
	}

	// The frontend learns how the window is framed from the URL.
	query := url.Values{}
	if runtime.GOOS == "windows" {
		opts.Frameless = true
		opts.Windows = application.WindowsWindow{
			NonClientRegionSupport:     true,
			WebView2CompositionHosting: true,
			WindowDidMoveDebounceMS:    100,
		}
		query.Set("titlebar", "custom")
		if supportsMica() {
			// Mica shows through wherever the page is transparent.
			opts.BackgroundType = application.BackgroundTypeTranslucent
			opts.BackgroundColour = application.NewRGBA(0, 0, 0, 0)
			opts.Windows.BackdropType = application.Mica
			query.Set("backdrop", "mica")
		}
	}
	opts.URL = "/"
	if len(query) > 0 {
		opts.URL += "?" + query.Encode()
	}
	return opts
}

// windowTheme is the native theme the window opens with; the frontend
// switches it later through SetWindowDark.
func windowTheme(t settings.Theme) application.Theme {
	switch t {
	case settings.ThemeDark:
		return application.Dark
	case settings.ThemeLight:
		return application.Light
	case settings.ThemeSystem:
	}
	return application.SystemDefault
}

// placement remembers the window's bounds and maximised state.
type placement struct {
	app  *application.App
	path string

	mu    sync.Mutex
	state winstate.State
	timer *time.Timer
}

func newPlacement(app *application.App) *placement {
	p := &placement{app: app}
	path, err := winstate.Path()
	if err != nil {
		app.Logger.Warn("window state: no config dir", "error", err)
	}
	p.path = path
	return p
}

// initial loads the saved state and returns where the window opens.
func (p *placement) initial(screens []*application.Screen) winstate.Rect {
	var (
		saved winstate.State
		ok    bool
	)
	if p.path != "" {
		saved, ok = winstate.Load(p.path)
	}
	list := make([]winstate.Screen, 0, len(screens))
	for _, s := range screens {
		list = append(list, winstate.Screen{
			WorkArea: winstate.Rect{X: s.WorkArea.X, Y: s.WorkArea.Y, Width: s.WorkArea.Width, Height: s.WorkArea.Height},
			Primary:  s.IsPrimary,
		})
	}
	bounds := winstate.Place(saved, ok, list, defaultBounds, minBounds)
	p.state = winstate.State{Bounds: bounds, Maximised: ok && saved.Maximised}
	return bounds
}

// track records the window's place as it changes and saves it, at the latest
// when the window closes.
func (p *placement) track(w *application.WebviewWindow) {
	update := func(*application.WindowEvent) { p.update(w) }
	for _, e := range []events.WindowEventType{
		events.Common.WindowDidMove,
		events.Common.WindowDidResize,
		events.Common.WindowMaximise,
		events.Common.WindowUnMaximise,
	} {
		w.OnWindowEvent(e, update)
	}
	w.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) { p.flush() })
}

// update reads the window's current place. The bounds of a maximised,
// minimised or full-screen window are not where it goes back to, so only
// the bounds of a normal window are kept.
func (p *placement) update(w *application.WebviewWindow) {
	if w.IsMinimised() || w.IsFullscreen() {
		return
	}
	maximised := w.IsMaximised()
	var b application.Rect
	if !maximised {
		b = w.Bounds()
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.Maximised = maximised
	if !maximised && b.Width > 0 && b.Height > 0 {
		p.state.Bounds = winstate.Rect{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}
	}
	if p.timer == nil {
		p.timer = time.AfterFunc(saveDelay, p.flush)
	} else {
		p.timer.Reset(saveDelay)
	}
}

// flush writes the state now.
func (p *placement) flush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.timer != nil {
		p.timer.Stop()
	}
	if p.path == "" {
		return
	}
	if err := winstate.Save(p.path, p.state); err != nil {
		p.app.Logger.Warn("window state: save failed", "error", err)
	}
}
