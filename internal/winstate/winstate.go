// Package winstate remembers where the main window was: its bounds and
// whether it was maximised, stored as JSON in the user's config directory.
//
// Coordinates are the GUI toolkit's device-independent pixels, absolute on
// the virtual desktop, the same space the screens' work areas are in.
package winstate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Rect is a rectangle on the virtual desktop.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (r Rect) empty() bool { return r.Width <= 0 || r.Height <= 0 }

// overlap returns the area r and o have in common.
func (r Rect) overlap(o Rect) int {
	w := min(r.X+r.Width, o.X+o.Width) - max(r.X, o.X)
	h := min(r.Y+r.Height, o.Y+o.Height) - max(r.Y, o.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

// State is what is saved: the bounds the window has when it is neither
// maximised nor minimised, and whether it was maximised.
type State struct {
	Bounds    Rect `json:"bounds"`
	Maximised bool `json:"maximised"`
}

// Screen is a connected display, by its work area (without taskbar or dock).
type Screen struct {
	WorkArea Rect
	Primary  bool
}

// Path returns where the state is stored: <config dir>/DiskVis/window.json.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "DiskVis", "window.json"), nil
}

// Load reads the state saved at path. A missing or unreadable file is no
// error worth reporting: the window then opens at its default place.
func Load(path string) (State, bool) {
	data, err := os.ReadFile(path) //nolint:gosec // our own file in the user's config dir
	if err != nil {
		return State{}, false
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil || s.Bounds.empty() {
		return State{}, false
	}
	return s, true
}

// Save writes s to path, creating its directory. The file is replaced
// atomically, so a crash mid-write never leaves half a file behind.
func Save(path string, s State) error {
	if s.Bounds.empty() {
		return errors.New("winstate: empty bounds")
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".window-*.json")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// Place returns where to open the window: the saved bounds when they are on
// a connected screen, moved and shrunk to fit inside that screen's work area;
// otherwise def's size (shrunk to fit) centred on the primary screen. The size
// never goes below minSize unless the screen is smaller still.
// With no screens known, the saved or default bounds are returned unchanged.
func Place(saved State, ok bool, screens []Screen, def, minSize Rect) Rect {
	target := saved.Bounds
	if !ok || target.empty() {
		ok = false
		target = def
	}
	if len(screens) == 0 {
		return target
	}

	var screen *Screen
	if ok {
		best := 0
		for i := range screens {
			if a := screens[i].WorkArea.overlap(target); a > best {
				best, screen = a, &screens[i]
			}
		}
	}
	if screen == nil {
		// Not saved, or saved on a display that is gone: centre on the
		// primary screen.
		screen = &screens[0]
		for i := range screens {
			if screens[i].Primary {
				screen = &screens[i]
				break
			}
		}
		ok = false
	}

	wa := screen.WorkArea
	target.Width = fit(target.Width, minSize.Width, wa.Width)
	target.Height = fit(target.Height, minSize.Height, wa.Height)
	if !ok {
		target.X = wa.X + (wa.Width-target.Width)/2
		target.Y = wa.Y + (wa.Height-target.Height)/2
		return target
	}
	target.X = clamp(target.X, wa.X, wa.X+wa.Width-target.Width)
	target.Y = clamp(target.Y, wa.Y, wa.Y+wa.Height-target.Height)
	return target
}

// fit returns v at least lo and at most hi, with hi winning when lo > hi.
func fit(v, lo, hi int) int {
	return min(max(v, lo), hi)
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	return min(max(v, lo), hi)
}
