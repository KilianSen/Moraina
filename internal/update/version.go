// Package update keeps DiskVis up to date from its GitHub releases: it
// finds the latest release, picks the file for this platform and the way
// DiskVis was installed, downloads it, verifies it against the release's
// signed checksums and stages it, and finally swaps it in (or runs the
// installer) when DiskVis restarts.
//
// Releases are versioned by date (CalVer): YYYY.M.N, without leading zeros,
// where N counts the releases of that month from 0 (2026.12.0, 2026.12.1,
// 2027.1.0). That is valid semver, so every package format accepts it, and
// it compares like semver: number by number.
package update

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Version is a release version: three numbers, YYYY.M.N for DiskVis.
type Version struct {
	Major, Minor, Patch int
}

// ParseVersion reads "2026.12.3" or "v2026.12.3". Pre-release and build
// suffixes ("-rc.1", "+abc") and anything that is not three plain numbers
// are refused: such builds ("dev", "dev-1a2b3c4") never update, and
// pre-releases are never offered.
func ParseVersion(s string) (Version, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("%q is not a version like 2026.12.0", s)
	}
	var n [3]int
	for i, p := range parts {
		// No signs, no leading zeros (semver), at most 9 digits.
		if p == "" || len(p) > 9 || (len(p) > 1 && p[0] == '0') || strings.Trim(p, "0123456789") != "" {
			return Version{}, fmt.Errorf("%q is not a version like 2026.12.0", s)
		}
		n[i], _ = strconv.Atoi(p) // cannot fail: checked above
	}
	return Version{n[0], n[1], n[2]}, nil
}

// String returns "2026.12.3".
func (v Version) String() string {
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// Compare returns -1, 0 or +1 as v is older than, the same as or newer
// than w.
func (v Version) Compare(w Version) int {
	if c := cmp.Compare(v.Major, w.Major); c != 0 {
		return c
	}
	if c := cmp.Compare(v.Minor, w.Minor); c != 0 {
		return c
	}
	return cmp.Compare(v.Patch, w.Patch)
}

// Newer reports whether v is newer than w.
func (v Version) Newer(w Version) bool { return v.Compare(w) > 0 }

// NextVersion returns the version the next release made at now gets, given
// the existing tags: the month's highest release counter plus one, or 0 for
// the month's first release. Tags that are not versions are ignored, and
// so are those of other months. The month is taken in UTC, so that the
// result does not depend on the machine's time zone.
func NextVersion(tags []string, now time.Time) Version {
	now = now.UTC()
	next := Version{now.Year(), int(now.Month()), 0}
	for _, t := range tags {
		v, err := ParseVersion(t)
		if err != nil || v.Major != next.Major || v.Minor != next.Minor {
			continue
		}
		next.Patch = max(next.Patch, v.Patch+1)
	}
	return next
}
