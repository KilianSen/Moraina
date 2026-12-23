package update

import (
	"testing"
	"time"
)

func TestParseVersion(t *testing.T) {
	for in, want := range map[string]Version{
		"2026.12.0":  {2026, 12, 0},
		"v2026.12.3": {2026, 12, 3},
		"2027.1.10":  {2027, 1, 10},
		"0.1.0":      {0, 1, 0},
	} {
		got, err := ParseVersion(in)
		if err != nil || got != want {
			t.Errorf("ParseVersion(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "dev", "dev-1a2b3c4", "2026.12", "2026.12.0.1", "2026.01.0",
		"2026.12.3-rc.1", "2026.12.3+abc", "v-1.2.3", "2026.12.x", "1234567890.1.1",
	} {
		if v, err := ParseVersion(in); err == nil {
			t.Errorf("ParseVersion(%q) = %v, want an error", in, v)
		}
	}
	if s := (Version{2026, 12, 3}).String(); s != "2026.12.3" {
		t.Errorf("String = %s", s)
	}
}

func TestCompare(t *testing.T) {
	newer := [][2]string{
		{"2026.12.10", "2026.12.9"},
		{"2027.1.0", "2026.12.9"},
		{"2026.12.1", "2026.12.0"},
		{"2026.12.0", "2026.11.31"},
		{"2026.12.0", "0.1.0"},
	}
	for _, p := range newer {
		a, _ := ParseVersion(p[0])
		b, _ := ParseVersion(p[1])
		if !a.Newer(b) || b.Newer(a) || a.Compare(b) != 1 || b.Compare(a) != -1 {
			t.Errorf("%s should be newer than %s", p[0], p[1])
		}
	}
	a, _ := ParseVersion("v2026.12.3")
	b, _ := ParseVersion("2026.12.3")
	if a.Compare(b) != 0 || a.Newer(b) {
		t.Error("equal versions compare unequal")
	}
}

func TestNextVersion(t *testing.T) {
	dec := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		tags []string
		now  time.Time
		want string
	}{
		{"no tags", nil, dec, "2026.12.0"},
		{"first of the month", []string{"v2026.11.0", "v2026.11.4"}, dec, "2026.12.0"},
		{"next in the month", []string{"v2026.12.0", "v2026.12.1"}, dec, "2026.12.2"},
		{"numeric, not lexical", []string{"v2026.12.9", "v2026.12.10", "v2026.12.2"}, dec, "2026.12.11"},
		{"gaps", []string{"v2026.12.0", "v2026.12.5"}, dec, "2026.12.6"},
		{"junk and pre-releases ignored", []string{"v0.1.0", "nightly", "v2026.12.3-rc.1", "2026.12.1"}, dec, "2026.12.2"},
		{"new year", []string{"v2026.12.4"}, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), "2027.1.0"},
		{"UTC month", []string{"v2026.12.0"}, time.Date(2027, 1, 1, 0, 30, 0, 0, time.FixedZone("CET", 3600)), "2026.12.1"},
		{"other year same month", []string{"v2025.12.7"}, dec, "2026.12.0"},
	}
	for _, c := range cases {
		if got := NextVersion(c.tags, c.now).String(); got != c.want {
			t.Errorf("%s: NextVersion = %s, want %s", c.name, got, c.want)
		}
	}
}
