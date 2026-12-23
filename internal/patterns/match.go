package patterns

import (
	"bytes"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Listing is the entries of one directory, as the scanner read them.
type Listing interface {
	Len() int
	Name(i int) string
	IsDir(i int) bool
	Size(i int) int64
}

// archiveSuffixes are the extensions the extracted-archive heuristic strips,
// longest first so that ".tar.gz" wins over ".gz"-less ".tar".
var archiveSuffixes = [][]byte{
	[]byte(".tar.gz"), []byte(".tar.xz"), []byte(".tar.bz2"), []byte(".tar.zst"),
	[]byte(".tgz"), []byte(".zip"), []byte(".7z"), []byte(".rar"), []byte(".tar"),
}

// Match recognizes the directory dir (an absolute path) or its entries l.
// If dir itself is recognized by what it contains (a rule with Inside),
// Match returns its tag and no entry tags, because the outermost match
// wins. Otherwise tags is nil when no entry matched, or has one tag per
// entry (0 for entries that did not match).
//
// Match is called for every directory a scan reads, so the common case
// (nothing matches) costs a folded copy of each name into a stack buffer
// and one or two map lookups, without allocating.
func (m *Matcher) Match(dir string, l Listing) (self Tag, tags []Tag) {
	var buf [256]byte
	ctx := listingCtx{m: m, dir: dir, l: l}
	if len(m.selfDirs) > 0 {
		if rules := m.selfDirs[string(m.foldTo(buf[:0], filepath.Base(dir)))]; rules != nil {
			for _, r := range rules {
				if ctx.has(r.inside) {
					return r.tag, nil
				}
			}
		}
	}

	var pathBuf [512]byte
	children := m.paths[string(m.foldTo(pathBuf[:0], dir))]
	n := l.Len()
	for i := range n {
		k := m.foldTo(buf[:0], l.Name(i))
		t := children[string(k)]
		if t == 0 {
			if l.IsDir(i) {
				t = m.matchDir(k, &ctx)
			} else {
				t = m.matchFile(k, i, &ctx)
			}
		}
		if t != 0 {
			if tags == nil {
				tags = make([]Tag, n)
			}
			tags[i] = t
		}
	}
	return 0, tags
}

// MatchPath recognizes a single absolute path by the path rules only. The
// scanner uses it for the scan root, which no listing contains.
func (m *Matcher) MatchPath(path string) Tag {
	path = filepath.Clean(path)
	parent := filepath.Dir(path)
	if parent == path {
		return 0
	}
	return m.paths[m.key(parent)][m.key(filepath.Base(path))]
}

func (m *Matcher) matchDir(k []byte, ctx *listingCtx) Tag {
	for _, r := range m.dirs[string(k)] {
		if r.markers.empty() || ctx.has(r.markers) {
			return r.tag
		}
	}
	return 0
}

func (m *Matcher) matchFile(k []byte, i int, ctx *listingCtx) Tag {
	if t := ctx.fileRule(m.fileNames[string(k)], i); t != 0 {
		return t
	}
	if dot := bytes.LastIndexByte(k, '.'); dot > 0 {
		if t := ctx.fileRule(m.fileExts[string(k[dot:])], i); t != 0 {
			return t
		}
	}
	if m.archive != 0 {
		for _, suf := range archiveSuffixes {
			if len(k) > len(suf) && bytes.HasSuffix(k, suf) {
				if ctx.hasDir(k[:len(k)-len(suf)]) {
					return m.archive
				}
				break
			}
		}
	}
	return 0
}

// foldTo appends s to b, in lower case if the matcher folds case. Names
// that are not pure ASCII take the slower, allocating path.
func (m *Matcher) foldTo(b []byte, s string) []byte {
	if !m.fold {
		return append(b, s...)
	}
	start := len(b)
	for i := range len(s) {
		c := s[i]
		if c >= utf8.RuneSelf {
			return append(b[:start], strings.ToLower(s)...)
		}
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		b = append(b, c)
	}
	return b
}

// listingCtx answers questions about one directory listing, building the
// lookup sets it needs only when a candidate rule asks for them.
type listingCtx struct {
	m   *Matcher
	dir string
	l   Listing

	names    map[string]bool // folded names of all entries
	exts     map[string]bool // folded extensions of all entries
	dirNames map[string]bool // folded names of the subdirectories
	base     string          // folded name of dir
	haveBase bool
}

func (c *listingCtx) index() {
	if c.names != nil {
		return
	}
	n := c.l.Len()
	c.names = make(map[string]bool, n)
	c.exts = map[string]bool{}
	c.dirNames = map[string]bool{}
	for i := range n {
		k := c.m.key(c.l.Name(i))
		c.names[k] = true
		if dot := strings.LastIndexByte(k, '.'); dot > 0 {
			c.exts[k[dot:]] = true
		}
		if c.l.IsDir(i) {
			c.dirNames[k] = true
		}
	}
}

// has reports whether the listing contains any name or extension of s.
func (c *listingCtx) has(s matchSet) bool {
	c.index()
	for n := range s.names {
		if c.names[n] {
			return true
		}
	}
	for e := range s.exts {
		if c.exts[e] {
			return true
		}
	}
	return false
}

func (c *listingCtx) hasDir(k []byte) bool {
	c.index()
	return c.dirNames[string(k)]
}

// fileRule returns the first of rules whose conditions entry i meets.
func (c *listingCtx) fileRule(rules []fileRule, i int) Tag {
	for _, r := range rules {
		if r.minSize > 0 && c.l.Size(i) < r.minSize {
			continue
		}
		if r.parents != nil {
			if !c.haveBase {
				c.base, c.haveBase = c.m.key(filepath.Base(c.dir)), true
			}
			if !r.parents[c.base] {
				continue
			}
		}
		return r.tag
	}
	return 0
}
