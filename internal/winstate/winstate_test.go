package winstate

import (
	"os"
	"path/filepath"
	"testing"
)

var (
	def     = Rect{Width: 1400, Height: 860}
	minSize = Rect{Width: 900, Height: 560}
	primary = Screen{WorkArea: Rect{X: 0, Y: 0, Width: 1920, Height: 1032}, Primary: true}
	// A second display to the left of the primary one, with a taskbar on top.
	left = Screen{WorkArea: Rect{X: -2560, Y: 40, Width: 2560, Height: 1400}}
)

func TestPlace(t *testing.T) {
	tests := []struct {
		name    string
		saved   State
		ok      bool
		screens []Screen
		want    Rect
	}{
		{
			name:    "nothing saved: default size centred on the primary screen",
			screens: []Screen{left, primary},
			want:    Rect{X: 260, Y: 86, Width: 1400, Height: 860},
		},
		{
			name:    "saved on the primary screen: unchanged",
			saved:   State{Bounds: Rect{X: 100, Y: 50, Width: 1000, Height: 700}},
			ok:      true,
			screens: []Screen{primary, left},
			want:    Rect{X: 100, Y: 50, Width: 1000, Height: 700},
		},
		{
			name:    "saved on the second screen: stays there",
			saved:   State{Bounds: Rect{X: -2000, Y: 100, Width: 1200, Height: 800}},
			ok:      true,
			screens: []Screen{primary, left},
			want:    Rect{X: -2000, Y: 100, Width: 1200, Height: 800},
		},
		{
			name:    "second screen unplugged: centred on the primary screen",
			saved:   State{Bounds: Rect{X: -2000, Y: 100, Width: 1200, Height: 800}},
			ok:      true,
			screens: []Screen{primary},
			want:    Rect{X: 360, Y: 116, Width: 1200, Height: 800},
		},
		{
			name:    "hanging off the bottom right: moved inside",
			saved:   State{Bounds: Rect{X: 1500, Y: 900, Width: 1000, Height: 700}},
			ok:      true,
			screens: []Screen{primary},
			want:    Rect{X: 920, Y: 332, Width: 1000, Height: 700},
		},
		{
			name:    "above the work area (title bar unreachable): moved down",
			saved:   State{Bounds: Rect{X: -2400, Y: 0, Width: 1000, Height: 700}},
			ok:      true,
			screens: []Screen{primary, left},
			want:    Rect{X: -2400, Y: 40, Width: 1000, Height: 700},
		},
		{
			name:    "bigger than the screen: shrunk to the work area",
			saved:   State{Bounds: Rect{X: -10, Y: -10, Width: 3000, Height: 2000}},
			ok:      true,
			screens: []Screen{primary},
			want:    Rect{X: 0, Y: 0, Width: 1920, Height: 1032},
		},
		{
			name:    "screen smaller than the minimum size: the screen wins",
			screens: []Screen{{WorkArea: Rect{Width: 800, Height: 500}, Primary: true}},
			want:    Rect{X: 0, Y: 0, Width: 800, Height: 500},
		},
		{
			name:    "smaller than the minimum size: grown",
			saved:   State{Bounds: Rect{X: 10, Y: 10, Width: 300, Height: 200}},
			ok:      true,
			screens: []Screen{primary},
			want:    Rect{X: 10, Y: 10, Width: 900, Height: 560},
		},
		{
			name:  "no screens known: the saved bounds as they are",
			saved: State{Bounds: Rect{X: 5, Y: 6, Width: 1000, Height: 700}},
			ok:    true,
			want:  Rect{X: 5, Y: 6, Width: 1000, Height: 700},
		},
		{
			name:    "no primary flagged: the first screen",
			screens: []Screen{{WorkArea: Rect{X: 100, Y: 0, Width: 1600, Height: 900}}},
			want:    Rect{X: 200, Y: 20, Width: 1400, Height: 860},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Place(tt.saved, tt.ok, tt.screens, def, minSize); got != tt.want {
				t.Errorf("Place() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSaveLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "DiskVis", "window.json")
	if _, ok := Load(path); ok {
		t.Fatal("Load of a missing file reported ok")
	}
	want := State{Bounds: Rect{X: -100, Y: 20, Width: 1300, Height: 800}, Maximised: true}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	// Saving again replaces the file.
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, ok := Load(path)
	if !ok || got != want {
		t.Fatalf("Load() = %+v, %v; want %+v", got, ok, want)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestLoadRejectsGarbage(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"broken.json": "{",
		"empty.json":  `{"bounds":{"x":0,"y":0,"width":0,"height":0}}`,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := Load(path); ok {
			t.Errorf("%s: Load reported ok", name)
		}
	}
	if err := Save(filepath.Join(dir, "x.json"), State{}); err == nil {
		t.Error("Save of empty bounds succeeded")
	}
}
