package scan

import (
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// Excluder decides which files and folders a scan skips. It is built once
// per scan and checked for every directory entry, so the check costs a map
// lookup of the name, folded into a stack buffer, plus a wildcard match per
// pattern, without allocating.
//
// Name patterns ("node_modules", "*.tmp", "Thumbs.db") are matched against
// every name; * matches any run of characters and ? one character. Absolute
// paths exclude that file or folder (and with it everything inside).
// Matching ignores case on Windows and macOS.
type Excluder struct {
	fold  bool
	names map[string]bool // exact names, folded
	globs []string        // folded patterns with wildcards
	// paths holds the excluded paths by their parent folder: the names
	// excluded in it, all folded.
	paths map[string]map[string]bool
	// full lists the excluded paths, folded, for links followed to a path
	// that may lie below one of them.
	full []string
}

// NewExcluder compiles exclude entries: names, patterns and absolute
// paths. Empty entries and relative paths are ignored. It returns nil when
// nothing is excluded.
func NewExcluder(entries []string) *Excluder {
	x := &Excluder{
		fold:  runtime.GOOS == "windows" || runtime.GOOS == "darwin",
		names: map[string]bool{},
		paths: map[string]map[string]bool{},
	}
	n := 0
	for _, e := range entries {
		e = strings.TrimSpace(e)
		switch {
		case e == "":
			continue
		case strings.ContainsRune(e, '/') || filepath.Separator == '\\' && strings.ContainsRune(e, '\\'):
			if !filepath.IsAbs(e) {
				continue
			}
			p := filepath.Clean(e)
			parent, name := filepath.Dir(p), filepath.Base(p)
			if parent == p || name == "" || name == string(filepath.Separator) {
				continue // a drive or share root: nothing to list it in
			}
			pk, nk := x.key(parent), x.key(name)
			if x.paths[pk] == nil {
				x.paths[pk] = map[string]bool{}
			}
			x.paths[pk][nk] = true
			x.full = append(x.full, x.key(p))
		case strings.ContainsAny(e, "*?"):
			x.globs = append(x.globs, x.key(e))
		default:
			x.names[x.key(e)] = true
		}
		n++
	}
	if n == 0 {
		return nil
	}
	return x
}

// key folds s the way names are compared.
func (x *Excluder) key(s string) string {
	if x.fold {
		return strings.ToLower(s)
	}
	return s
}

// inDir returns the names excluded by path in the directory dir, or nil.
func (x *Excluder) inDir(dir string) map[string]bool {
	if len(x.paths) == 0 {
		return nil
	}
	var buf [512]byte
	return x.paths[string(x.foldTo(buf[:0], dir))]
}

// match reports whether the entry name, in a directory whose path
// exclusions are byPath (from inDir), is excluded.
func (x *Excluder) match(byPath map[string]bool, name string) bool {
	var buf [256]byte
	k := x.foldTo(buf[:0], name)
	if x.names[string(k)] || byPath[string(k)] {
		return true
	}
	for _, g := range x.globs {
		if wildMatch(g, k) {
			return true
		}
	}
	return false
}

// covers reports whether path is an excluded path or lies inside one.
func (x *Excluder) covers(path string) bool {
	if x == nil {
		return false
	}
	k := x.key(filepath.Clean(path))
	for _, p := range x.full {
		if inside(p, k) {
			return true
		}
	}
	return false
}

// foldTo appends s to buf, lowercased if x folds. ASCII is folded in
// place; other text goes through strings.ToLower, which allocates, but only
// for names that are not plain ASCII.
func (x *Excluder) foldTo(buf []byte, s string) []byte {
	if !x.fold {
		return append(buf, s...)
	}
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return append(buf, strings.ToLower(s)...)
		}
	}
	for i := range len(s) {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf = append(buf, c)
	}
	return buf
}

// wildMatch matches name against pattern, where * matches any run of bytes and
// ? one character. It backtracks only to the last star, so it runs in
// linear time for the patterns people write.
func wildMatch(pattern string, name []byte) bool {
	p, n := 0, 0
	star, mark := -1, 0
	for n < len(name) {
		switch {
		case p < len(pattern) && pattern[p] == '?':
			_, size := utf8.DecodeRune(name[n:])
			p++
			n += size
		case p < len(pattern) && pattern[p] == '*':
			star, mark = p, n
			p++
		case p < len(pattern) && pattern[p] == name[n]:
			p++
			n++
		case star >= 0:
			p = star + 1
			mark++
			n = mark
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}
