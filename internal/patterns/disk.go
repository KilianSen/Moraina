package patterns

import (
	"bufio"
	"io"
	"os"
	"strings"
)

// The few rule conditions that look beyond the listing being matched read
// the disk directly. They run only for candidates (a directory whose name
// and contents already fit a rule), so their cost does not add up.

// maxGitignore caps how much of a .gitignore is read.
const maxGitignore = 256 << 10

// readGitignore returns the folded names of the plain entries of the
// .gitignore at path ("build", "/build", "build/", "**/build", "build/*"
// all list "build"). Patterns with wildcards or inner slashes and negations
// are ignored: they only make DiskVis less sure, never wrongly sure.
func (m *Matcher) readGitignore(path string) map[string]bool {
	f, err := os.Open(path) //nolint:gosec // the .gitignore of a directory being scanned
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	names := map[string]bool{}
	sc := bufio.NewScanner(io.LimitReader(f, maxGitignore))
	for sc.Scan() {
		if n := gitignoreName(sc.Text()); n != "" {
			names[m.key(n)] = true
		}
	}
	return names
}

// gitignoreName returns the directory name a .gitignore line lists, or "".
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
