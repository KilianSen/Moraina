package main

import (
	"path/filepath"
	"runtime"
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
	file := filepath.Join(t.TempDir(), "nas.diskvis")
	for _, tc := range []struct {
		args       []string
		open, scan string
	}{
		{[]string{"--open", file}, file, ""},
		{[]string{"--open=" + file}, file, ""},
		{[]string{file}, file, ""},
		{[]string{filepath.Join(filepath.Dir(file), "NAS.DiskVis")}, filepath.Join(filepath.Dir(file), "NAS.DiskVis"), ""},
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
