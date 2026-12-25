package patterns

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// A package of a monorepo (a JavaScript workspace) has no lockfile or Git
// repository of its own: they are at the workspace's root, which installs
// every member's dependencies, so a member's node_modules is as rebuildable
// as the root's. And its build output is usually ignored by the
// repository's .gitignore at the root ("dist" there ignores every dist
// below), not by one beside it. These conditions look up the tree, read
// the disk directly and run only for candidates (a directory that fits a
// rule otherwise), like the other disk conditions (disk.go).

// maxUp bounds how many folders above a candidate are looked at.
const maxUp = 12

// maxManifest caps how much of a package.json or workspace file is read.
const maxManifest = 1 << 20

// dirInfoTTL is how long what was read about a folder is reused: long
// enough for one scan's many members of a workspace, short enough that a
// later scan sees a changed workspace file.
const dirInfoTTL = 30 * time.Second

// maxDirInfos bounds the cache; past it the cache starts over.
const maxDirInfos = 4096

// dirInfo is what the up-the-tree conditions need to know about a folder.
type dirInfo struct {
	read time.Time
	// gitRoot: the folder has a .git (a repository, worktree or
	// submodule): neither looking for a workspace nor reading .gitignore
	// files goes above it.
	gitRoot bool
	// members are the globs of the workspace whose root this folder is
	// (package.json "workspaces", pnpm-workspace.yaml, lerna.json), with
	// "!" for exclusions; nil if it is no workspace root.
	members []string
	// ignore holds the lines of the folder's .gitignore, nil without one.
	ignore []string
}

// dirInfos caches dirInfo by folded folder path, per Matcher.
type dirInfos struct {
	mu sync.Mutex
	m  map[string]*dirInfo
}

// info returns what is known about dir, read from the disk if not cached.
func (m *Matcher) info(dir string) *dirInfo {
	k := m.key(dir)
	m.infos.mu.Lock()
	if d := m.infos.m[k]; d != nil && time.Since(d.read) < dirInfoTTL {
		m.infos.mu.Unlock()
		return d
	}
	m.infos.mu.Unlock()
	d := m.readInfo(dir)
	m.infos.mu.Lock()
	if m.infos.m == nil || len(m.infos.m) >= maxDirInfos {
		m.infos.m = map[string]*dirInfo{}
	}
	m.infos.m[k] = d
	m.infos.mu.Unlock()
	return d
}

func (m *Matcher) readInfo(dir string) *dirInfo {
	d := &dirInfo{read: time.Now()}
	if _, err := os.Lstat(m.os.join(dir, ".git")); err == nil {
		d.gitRoot = true
	}
	d.ignore = readLines(m.os.join(dir, ".gitignore"), maxGitignore)
	d.members = m.workspaceMembers(dir)
	return d
}

// workspaceMembers returns the member globs of the workspace rooted at
// dir, nil if dir is no workspace root.
func (m *Matcher) workspaceMembers(dir string) []string {
	var out []string
	if data := readFile(m.os.join(dir, "package.json")); data != nil {
		// npm, Yarn and Bun: "workspaces": [globs] or {"packages": [globs]}.
		var pkg struct {
			Workspaces json.RawMessage `json:"workspaces"`
		}
		if json.Unmarshal(data, &pkg) == nil && len(pkg.Workspaces) > 0 {
			var list []string
			var obj struct {
				Packages []string `json:"packages"`
			}
			if json.Unmarshal(pkg.Workspaces, &list) == nil {
				out = append(out, list...)
			} else if json.Unmarshal(pkg.Workspaces, &obj) == nil {
				out = append(out, obj.Packages...)
			}
		}
	}
	if lines := readLines(m.os.join(dir, "pnpm-workspace.yaml"), maxManifest); lines != nil {
		out = append(out, yamlList(lines, "packages")...)
	}
	if data := readFile(m.os.join(dir, "lerna.json")); data != nil {
		var l struct {
			Packages []string `json:"packages"`
		}
		if json.Unmarshal(data, &l) == nil {
			if l.Packages == nil {
				l.Packages = []string{"packages/*"} // Lerna's default
			}
			out = append(out, l.Packages...)
		}
	}
	return out
}

// inWorkspace reports whether the project folder dir (holding the
// candidate) is a member of a workspace whose root, up the tree but not
// above the repository's, has an entry s lists (a lockfile, .git).
func (m *Matcher) inWorkspace(dir string, s matchSet) bool {
	if m.info(dir).gitRoot {
		return false // a repository of its own
	}
	for up, a := 0, dir; up < maxUp; up++ {
		if a = m.os.parent(a); a == "" {
			break
		}
		info := m.info(a)
		if info.members != nil && m.isMember(m.rel(a, dir), info.members) && m.dirHas(a, s) {
			return true
		}
		if info.gitRoot {
			break
		}
	}
	return false
}

// isMember reports whether the slash-separated path rel (from a workspace
// root) matches the workspace's member globs, exclusions ("!glob") applied
// in order.
func (m *Matcher) isMember(rel string, globs []string) bool {
	in := false
	for _, g := range globs {
		neg := strings.HasPrefix(g, "!")
		g = strings.TrimPrefix(g, "!")
		g = strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(g), "/"), "./")
		if g == "" {
			continue
		}
		if globMatch(m.key(g), rel) {
			in = !neg
		}
	}
	return in
}

// rel returns the path of dir below the folder a, slash-separated and
// folded as the matcher folds; dir must lie below a.
func (m *Matcher) rel(a, dir string) string {
	r := strings.TrimLeft(dir[len(a):], `/\`)
	if m.os.windows {
		r = strings.ReplaceAll(r, `\`, "/")
	}
	return m.key(r)
}

// dirHas reports whether the folder dir has an entry s lists.
func (m *Matcher) dirHas(dir string, s matchSet) bool {
	for n := range s.names {
		if _, err := os.Lstat(m.os.join(dir, n)); err == nil {
			return true
		}
	}
	if len(s.exts) > 0 {
		return m.parentHas(m.os.join(dir, "x"), s)
	}
	return false
}

// ancestorIgnores reports whether Git ignores the folder named k (folded)
// in dir through the .gitignore files of the folders from the
// repository's root down to dir (dir's own included). A folder outside a
// repository is never ignored this way: Git reads no .gitignore there.
//
// Only patterns that ignore a folder as a whole count ("dist", "dist/",
// "**/dist", "packages/*/dist"): one that ignores its contents ("dist/*")
// lets negations bring files back. Within a file the last matching line
// wins, and a deeper file overrides a higher one, as in Git; nothing
// inside a folder ignored as a whole can be brought back, so only
// negations of the folder itself matter.
func (m *Matcher) ancestorIgnores(dir, k string) bool {
	var chain []string // dir, then the folders above it, up to the repository's root
	found := false
	for up, a := 0, dir; up <= maxUp && a != ""; up++ {
		chain = append(chain, a)
		if m.info(a).gitRoot {
			found = true
			break
		}
		a = m.os.parent(a)
	}
	if !found {
		return false
	}
	ignored := false
	for _, a := range slices.Backward(chain) {
		rel := m.rel(a, dir)
		if rel != "" {
			rel += "/"
		}
		rel += k
		for _, line := range m.info(a).ignore {
			if v, ok := m.gitignoreLine(line, rel); ok {
				ignored = v
			}
		}
	}
	return ignored
}

// gitignoreLine applies one .gitignore line to the folder at rel (slash-
// separated, folded, from the .gitignore's folder): ok is set if it
// matches, ignored if it ignores rather than brings back.
func (m *Matcher) gitignoreLine(line, rel string) (ignored, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return false, false
	}
	neg := line[0] == '!'
	if neg {
		line = line[1:]
	}
	line = strings.TrimPrefix(line, `\`)
	if !neg && (strings.HasSuffix(line, "/*") || strings.HasSuffix(line, "/**")) {
		return false, false // the contents only, not the folder
	}
	pat := m.key(strings.TrimRight(line, "/"))
	if pat == "" {
		return false, false
	}
	anywhere := !strings.Contains(strings.TrimPrefix(pat, "/"), "/")
	pat = strings.TrimPrefix(pat, "/")
	if anywhere && !strings.HasPrefix(line, "/") {
		pat = "**/" + pat // a name alone matches at any depth
	}
	if !globMatch(pat, rel) {
		return false, false
	}
	return !neg, true
}

// globMatch matches the slash-separated path name against the glob pat,
// whose "**" elements match any number of elements and whose other
// elements are path.Match patterns. A malformed pattern matches nothing.
func globMatch(pat, name string) bool {
	return globElems(strings.Split(pat, "/"), strings.Split(name, "/"))
}

func globElems(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			rest := pat[1:]
			for i := 0; i <= len(name); i++ {
				if globElems(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], name[0]); err != nil || !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

// yamlList returns the items of the list under the top-level key of a
// simple YAML file (pnpm-workspace.yaml): "key:" then "- item" lines, or
// "key: [a, b]".
func yamlList(lines []string, key string) []string {
	var out []string
	in := false
	for _, raw := range lines {
		line := raw
		if i := strings.Index(line, " #"); i >= 0 {
			line = line[:i]
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		top := line[0] != ' ' && line[0] != '\t' && line[0] != '-'
		if top {
			in = false
			v, ok := strings.CutPrefix(trimmed, key+":")
			if !ok {
				continue
			}
			if flow, ok := flowList(v); ok {
				out = append(out, flow...)
				continue
			}
			in = true
			continue
		}
		if item, ok := strings.CutPrefix(trimmed, "-"); in && ok {
			if item = unquote(item); item != "" {
				out = append(out, item)
			}
		}
	}
	return out
}

// flowList parses a YAML flow list ("[a, 'b']"); ok is false for
// anything else.
func flowList(v string) (items []string, ok bool) {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "[") || !strings.HasSuffix(v, "]") {
		return nil, false
	}
	for item := range strings.SplitSeq(v[1:len(v)-1], ",") {
		if item = unquote(item); item != "" {
			items = append(items, item)
		}
	}
	return items, true
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		s = s[1 : len(s)-1]
	}
	return s
}

// readFile returns the contents of a small file, nil if it cannot be read
// or is too large.
func readFile(name string) []byte {
	f, err := os.Open(name) //nolint:gosec // a project file above a directory being scanned
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxManifest+1))
	if err != nil || len(data) > maxManifest {
		return nil
	}
	return data
}

// readLines returns the lines of the start of a text file (at most limit
// bytes), nil if it cannot be read.
func readLines(name string, limit int64) []string {
	f, err := os.Open(name) //nolint:gosec // a project file above a directory being scanned
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	lines := []string{}
	sc := bufio.NewScanner(io.LimitReader(f, limit))
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}
