package patterns

import (
	"bufio"
	"io"
	"os"
	"path"
	"strings"
)

// The few rule conditions that look beyond the listing being matched read
// the disk directly. They run only for candidates (a directory whose name
// and contents already fit a rule), so their cost does not add up.

// maxGitignore caps how much of a .gitignore is read.
const maxGitignore = 256 << 10

// readGitignore returns the folded names of the plain entries of the
// .gitignore file ("build", "/build", "build/", "**/build", "build/*"
// all list "build"). Other patterns with wildcards or inner slashes are
// left out, which only makes DiskVis less sure.
//
// Negations work the other way, so they are not left out: an entry that a
// negation names ("!build/") is not ignored, nor one whose contents a
// negation may bring back ("build/*" with "!build/icons/" or "!.gitkeep":
// Git keeps those files, and deleting the folder loses them). Only when the
// folder itself is ignored ("build/") can nothing inside it come back.
func (m *Matcher) readGitignore(file string) map[string]bool {
	f, err := os.Open(file) //nolint:gosec // the .gitignore of a directory being scanned
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	type entry struct{ whole bool } // whole: the folder itself is ignored, not only its contents
	listed := map[string]*entry{}
	var negs []negation
	sc := bufio.NewScanner(io.LimitReader(f, maxGitignore))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if neg, ok := strings.CutPrefix(line, "!"); ok {
			// Names are compared folded where the file system ignores case,
			// as Git there does (core.ignorecase).
			if n, ok := parseNegation(m.key(neg)); ok {
				negs = append(negs, n)
			}
			continue
		}
		n := m.key(gitignoreName(line))
		if n == "" {
			continue
		}
		e := listed[n]
		if e == nil {
			e = &entry{}
			listed[n] = e
		}
		e.whole = e.whole || (!strings.HasSuffix(line, "/*") && !strings.HasSuffix(line, "/**"))
	}
	names := map[string]bool{}
	for n, e := range listed {
		ignored := true
		for _, neg := range negs {
			self, inside := neg.reaches(n)
			if self || (inside && !e.whole) {
				ignored = false
				break
			}
		}
		if ignored {
			names[n] = true
		}
	}
	return names
}

// gitignoreName returns the directory name a .gitignore line lists, or "".
// Negations are handled by readGitignore.
func gitignoreName(line string) string {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' || line[0] == '!' {
		return ""
	}
	for _, suf := range []string{"/**", "/*", "/"} {
		line = strings.TrimSuffix(line, suf)
	}
	line = strings.TrimPrefix(line, "**/")
	line = strings.TrimPrefix(line, "/")
	if line == "" || strings.ContainsAny(line, `/\*?[!`) {
		return ""
	}
	return line
}

// negation is a "!" line of a .gitignore, split into path elements.
type negation struct {
	elems []string
	// anywhere: the pattern matches at any depth (no slash but at the end,
	// or a leading "**/"), not only beside the .gitignore.
	anywhere bool
}

// parseNegation parses the pattern p of a negation (the line after "!").
func parseNegation(p string) (negation, bool) {
	p = strings.TrimPrefix(strings.TrimSpace(p), `\`)
	p = strings.TrimRight(p, "/")
	rooted := strings.HasPrefix(p, "/")
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return negation{}, false
	}
	n := negation{elems: strings.Split(p, "/")}
	switch {
	case n.elems[0] == "**":
		n.elems, n.anywhere = n.elems[1:], true
	case len(n.elems) == 1 && !rooted:
		n.anywhere = true
	}
	return n, len(n.elems) > 0
}

// reaches reports whether the negation may match the entry name beside the
// .gitignore itself (self), or something inside it (inside). Patterns
// that cannot be told apart count as matching.
func (n negation) reaches(name string) (self, inside bool) {
	first, err := path.Match(n.elems[0], name)
	if err != nil {
		return true, true
	}
	if n.anywhere {
		// It may match at every depth below any entry.
		return first && len(n.elems) == 1, true
	}
	if !first {
		return false, false
	}
	return len(n.elems) == 1, len(n.elems) > 1
}

// parentHas reports whether the directory containing dir has an entry that
// s lists.
func (m *Matcher) parentHas(dir string, s matchSet) bool {
	parent := m.os.parent(dir)
	if parent == "" {
		return false
	}
	f, err := os.Open(parent) //nolint:gosec // the parent of a directory being scanned
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	names, _ := f.Readdirnames(-1)
	for _, n := range names {
		k := m.key(n)
		if s.names[k] {
			return true
		}
		if dot := strings.LastIndexByte(k, '.'); dot > 0 && s.exts[k[dot:]] {
			return true
		}
	}
	return false
}
