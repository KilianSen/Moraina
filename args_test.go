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
