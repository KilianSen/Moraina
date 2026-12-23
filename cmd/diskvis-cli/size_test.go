package main

import (
	"errors"
	"testing"
)

func TestParseSize(t *testing.T) {
	good := []struct {
		in   string
		want int64
	}{
		{"0", 0},
		{"4096", 4096},
		{"10b", 10},
		{"1K", 1024},
		{"1kb", 1024},
		{"2KiB", 2048},
		{"100MB", 100 << 20},
		{"1.5GB", 3 << 29},
		{" 2 g ", 2 << 30},
		{"1TiB", 1 << 40},
		{"1pb", 1 << 50},
	}
	for _, c := range good {
		got, err := parseSize(c.in)
		if err != nil || got != c.want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"", "MB", "-5MB", "12XB", "1.2.3MB", "1e3", "99999999EB", "100000PB"} {
		if got, err := parseSize(in); !errors.Is(err, errBadSize) {
			t.Errorf("parseSize(%q) = %d, %v; want errBadSize", in, got, err)
		}
	}
}

func TestHumanSize(t *testing.T) {
	cases := map[int64]string{
		0:                "0 B",
		1023:             "1023 B",
		1024:             "1.0 KB",
		1536:             "1.5 KB",
		5 << 20:          "5.0 MB",
		3 << 29:          "1.5 GB",
		1<<40 + 1<<39:    "1.5 TB",
		int64(100) << 30: "100.0 GB",
	}
	for in, want := range cases {
		if got := humanSize(in); got != want {
			t.Errorf("humanSize(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestThousands(t *testing.T) {
	cases := map[int64]string{
		0:         "0",
		999:       "999",
		1000:      "1,000",
		1234567:   "1,234,567",
		-1234567:  "-1,234,567",
		100000000: "100,000,000",
	}
	for in, want := range cases {
		if got := thousands(in); got != want {
			t.Errorf("thousands(%d) = %q, want %q", in, got, want)
		}
	}
}
