package patterns

import (
	"bytes"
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
// and one or two map lookups, without allocating. Conditions that cost more
// (the path check of project rules, reading a .gitignore or the parent
// directory) run only for entries that already fit a rule otherwise.
func (m *Matcher) Match(dir string, l Listing) (self Tag, tags []Tag) {
	dir = m.canonical(dir)
	var buf [256]byte
	ctx := listingCtx{m: m, dir: dir, l: l}
	if len(m.selfDirs) > 0 {
		if rules := m.selfDirs[string(m.foldTo(buf[:0], m.os.base(dir)))]; rules != nil {
			for i := range rules {
				if ctx.has(rules[i].inside) && ctx.confirmSelf(&rules[i]) {
					return rules[i].tag, nil
				}
			}
		}
	}

	var pathBuf [512]byte
	dk := m.foldTo(pathBuf[:0], dir)
	children := m.paths[string(dk)]
	var childTag Tag
	if len(m.childOf) > 0 {
		childTag = m.childOf[string(dk)]
	}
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
		if t == 0 {
			t = childTag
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
	path, abs := m.os.clean(m.canonical(path))
	if !abs {
		return 0
	}
	parent, name, ok := m.os.split(path)
	if !ok {
		return 0
	}
	if t := m.paths[m.key(parent)][m.key(name)]; t != 0 {
		return t
	}
	return m.childOf[m.key(parent)]
}

// canonical returns the absolute path p with a drive letter that stands
// for another place (Env.DriveAlias) replaced by that place, and p itself
// otherwise. Rules about paths then apply to a scan through a subst or
// network drive as to the place itself.
func (m *Matcher) canonical(p string) string {
	if m.alias == nil {
		return p
	}
	if a := m.alias(p); a != "" {
		if c, abs := m.os.clean(a); abs {
			return c
		}
	}
	return p
}

func (m *Matcher) matchDir(k []byte, ctx *listingCtx) Tag {
	rules := m.dirs[string(k)]
	for i := range rules {
		if ctx.confirm(&rules[i], k) {
			return rules[i].tag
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
	inApp    int8            // 0 unknown, 1 no, 2 yes
	ignored  map[string]bool // folded names the .gitignore beside lists
	readIgn  bool
}

// confirm checks the conditions of the directory rule r for the entry
// named k (folded) of this listing.
func (c *listingCtx) confirm(r *dirRule, k []byte) bool {
	switch {
	case !r.markers.empty() && !c.has(r.markers):
		return false
	case !r.evidence.empty() && !c.has(r.evidence) && (!r.workspace || !c.m.inWorkspace(c.dir, r.evidence)):
		return false
	case r.project && c.inSoftware():
		return false
	case r.gitignored && !c.gitignores(k) && !c.m.ancestorIgnores(c.dir, string(k)):
		return false
	}
	return true
}

// confirmSelf checks the conditions of the rule r, whose Inside the
// listing has, for the listed directory itself.
func (c *listingCtx) confirmSelf(r *dirRule) bool {
	if r.project && c.inSoftware() {
		return false
	}
	return r.markers.empty() || c.m.parentHas(c.dir, r.markers)
}

// inSoftware reports whether the listed directory lies inside installed
// software (see appTree).
func (c *listingCtx) inSoftware() bool {
	if c.inApp == 0 {
		var buf [512]byte
		c.inApp = 1
		if c.m.inApp(c.m.foldTo(buf[:0], c.dir)) {
			c.inApp = 2
		}
	}
	return c.inApp == 2
}

// gitignores reports whether the .gitignore in the listed directory lists
// the entry k, read once per listing and only for candidates.
func (c *listingCtx) gitignores(k []byte) bool {
	if !c.readIgn {
		c.readIgn = true
		c.index()
		if c.names[".gitignore"] {
			c.ignored = c.m.readGitignore(c.m.os.join(c.dir, ".gitignore"))
		}
	}
	return c.ignored[string(k)]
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
				c.base, c.haveBase = c.m.key(c.m.os.base(c.dir)), true
			}
			if !r.parents[c.base] {
				continue
			}
		}
		return r.tag
	}
	return 0
}
