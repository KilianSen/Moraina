package main

import (
	"path/filepath"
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
