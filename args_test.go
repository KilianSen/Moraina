package main

import (
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestParseArgs(t *testing.T) {
	abs := func(p string) string {
		a, err := filepath.Abs(p)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	dir := t.TempDir()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"--scan", dir}, dir},
		{[]string{"-scan", dir}, dir},
		{[]string{"--scan=" + dir}, dir},
		{[]string{dir}, dir},
		{[]string{"-psn_0_12345", dir}, dir},
		{[]string{"--unknown", "--scan", dir, "other"}, dir},
		{[]string{"other", "--scan", dir}, dir}, // --scan wins over a bare path
		{[]string{"--scan"}, ""},                // no value
		{[]string{"--", "-odd-name"}, abs("-odd-name")},
		{[]string{"rel"}, abs("rel")},
		{[]string{"--scan", "a b", "--verbose"}, abs("a b")},
	} {
		if got := parseArgs(tc.args).scanPath; got != tc.want {
			t.Errorf("parseArgs(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestParseArgsOpen(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nas.moraina")
	for _, tc := range []struct {
		args       []string
		open, scan string
	}{
		{[]string{"--open", file}, file, ""},
		{[]string{"--open=" + file}, file, ""},
		{[]string{file}, file, ""},
		{[]string{filepath.Join(filepath.Dir(file), "NAS.Moraina")}, filepath.Join(filepath.Dir(file), "NAS.Moraina"), ""},
		{[]string{"--open", file, "--scan", "x"}, file, mustAbs(t, "x")},
	} {
		got := parseArgs(tc.args)
		if got.openPath != tc.open || got.scanPath != tc.scan {
			t.Errorf("parseArgs(%q) = open %q scan %q, want %q, %q", tc.args, got.openPath, got.scanPath, tc.open, tc.scan)
		}
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestParseArgsTrayAndDir(t *testing.T) {
	if !parseArgs([]string{"--tray"}).tray || parseArgs([]string{"x"}).tray {
		t.Fatal("--tray not read")
	}
	dir := t.TempDir()
	if got, want := parseArgsIn([]string{"--scan", "sub"}, dir).scanPath, filepath.Join(dir, "sub"); got != want {
		t.Fatalf("relative to %s: %q, want %q", dir, got, want)
	}
	if got := parseArgsIn([]string{"--scan", dir}, "/elsewhere").scanPath; got != dir {
		t.Fatalf("absolute path changed: %q", got)
	}
}

func TestParseArgsQuotedDrive(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows command lines only")
	}
	// Explorer's "%V" for a drive: "C:\" reaches the program as C:".
	if got := parseArgs([]string{"--scan", `C:"`}).scanPath; got != `C:\` {
		t.Fatalf("got %q", got)
	}
}

func TestParseArgsTabs(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	file := filepath.Join(dir, "s.moraina")
	got := parseArgs([]string{"--open", file, "--scan", a, "--scan=" + b, "--active", "1"})
	want := []LaunchTab{{"open", file}, {"scan", a}, {"scan", b}}
	if !slices.Equal(got.tabs, want) || got.active != 1 {
		t.Fatalf("tabs = %+v active %d, want %+v active 1", got.tabs, got.active, want)
	}
	if got.scanPath != a || got.openPath != file {
		t.Fatalf("first scan %q, first open %q", got.scanPath, got.openPath)
	}
	for _, tc := range []struct {
		args   []string
		tabs   int
		active int
	}{
		{nil, 0, -1},
		{[]string{a}, 1, -1},
		{[]string{"--scan", a, "--active=0"}, 1, 0},
		{[]string{"--scan", a, "--active", "5"}, 1, -1},  // out of range
		{[]string{"--scan", a, "--active", "-1"}, 1, -1}, // negative
		{[]string{"--scan", a, "--active", "x"}, 1, -1},
		{[]string{"--scan", a, "--active"}, 1, -1}, // no value
		{[]string{"--scan", a, file}, 2, -1},       // a bare saved scan joins
		{[]string{"--scan", a, "other"}, 1, -1},    // a bare folder does not
	} {
		got := parseArgs(tc.args)
		if len(got.tabs) != tc.tabs || got.active != tc.active {
			t.Errorf("parseArgs(%q) = %d tabs, active %d; want %d, %d", tc.args, len(got.tabs), got.active, tc.tabs, tc.active)
		}
	}
}

func TestParseArgsEmbedding(t *testing.T) {
	for _, args := range [][]string{{"-Embedding"}, {"%1", "-Embedding"}, {"/Embedding"}, {"-embedding", "%1"}} {
		got := parseArgs(args)
		if !got.embedding || got.scanPath != "" || got.openPath != "" || got.tray {
			t.Errorf("%q: %+v", args, got)
		}
	}
	if parseArgs([]string{"--tray"}).embedding {
		t.Error("embedding without -Embedding")
	}
}

func TestParseArgsNewTabAndBarePaths(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	f1, f2 := filepath.Join(dir, "1.moraina"), filepath.Join(dir, "2.moraina")
	for _, tc := range []struct {
		args []string
		want []LaunchTab
	}{
		{[]string{"--new-tab", "--scan", a, "-new-tab"}, []LaunchTab{{tabNew, ""}, {tabScan, a}, {tabNew, ""}}},
		// Several bare paths, as a file manager passes them (%F).
		{[]string{f1, f2}, []LaunchTab{{tabOpen, f1}, {tabOpen, f2}}},
		{[]string{a, f1, b}, []LaunchTab{{tabScan, a}, {tabOpen, f1}, {tabScan, b}}},
		{[]string{"--", f1, "-odd"}, []LaunchTab{{tabOpen, f1}, {tabScan, filepath.Join(mustAbs(t, "."), "-odd")}}},
		// With --scan, bare folders are ignored; with --open, bare files too.
		{[]string{"--scan", a, b, f1}, []LaunchTab{{tabScan, a}, {tabOpen, f1}}},
		{[]string{"--open", f1, f2, a}, []LaunchTab{{tabOpen, f1}}},
		{[]string{"-Embedding", "%1"}, []LaunchTab{}},
	} {
		got := parseArgs(tc.args)
		if !slices.Equal(got.tabs, tc.want) {
			t.Errorf("parseArgs(%q) = %+v, want %+v", tc.args, got.tabs, tc.want)
		}
	}
}
