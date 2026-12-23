// Package patterns recognizes well-known kinds of disk usage (dependency
// folders, build output, caches, temp files, disk images, ...) and says how
// safe they are to remove. Rules are data, compiled into lookup tables so
// that matching one directory listing costs a few map lookups per entry.
package patterns

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Tag identifies the rule that matched a node: rule i of Rules has tag i+1,
// and 0 means no rule matched.
type Tag uint16

// Safety says what removing a match costs.
type Safety string

const (
	// Safe matches are regenerated automatically (caches, temp files).
	Safe Safety = "safe"
	// Rebuildable matches need a reinstall or rebuild (node_modules, target).
	Rebuildable Safety = "rebuildable"
	// Review matches may be personal data and need a human look (ISOs, archives).
	Review Safety = "review"
)

// Rule describes one kind of recognizable disk usage.
type Rule struct {
	Tag         Tag    `json:"tag"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Safety      Safety `json:"safety"`
	Description string `json:"description"`
	// Command is the proper way to clean up, when there is one (for example
	// "docker system prune"); deleting files behind a tool's back can leave
	// its index inconsistent.
	Command string `json:"command,omitempty"`
}

// spec is how a rule matches. A rule matches an entry if any of its kinds
// (dirs, paths, files, heuristic) matches.
type spec struct {
	// OS restricts the rule to these GOOS values ("unix" = linux and darwin).
	OS []string `json:"os"`
	// Dirs are directory names. Markers, if given, must exist beside the
	// directory (a name or "*.ext"); Inside, if given, must exist in it.
	Dirs    []string `json:"dirs"`
	Markers []string `json:"markers"`
	Inside  []string `json:"inside"`
	// Paths are absolute paths per OS key (windows, darwin, linux, unix) of
	// files or directories. "~" is the home directory and ${VAR} expands an
	// environment variable; a path with an unset variable is dropped.
	Paths map[string][]string `json:"paths"`
	// Files are file names or "*.ext" patterns, optionally only at least
	// MinSize bytes large or only directly inside a directory named one of
	// Parents.
	Files   []string `json:"files"`
	MinSize int64    `json:"minSize"`
	Parents []string `json:"parents"`
	// Heuristic names a built-in matcher; "extracted-archive" is the only one.
	Heuristic string `json:"heuristic"`
}

type ruleFile struct {
	Rule
	Match spec `json:"match"`
}

//go:embed rules.json
var rulesJSON []byte

// Env is the environment rule paths are expanded in.
type Env struct {
	GOOS   string
	Home   string
	Getenv func(string) string
}

// HostEnv is the environment of the running process.
func HostEnv() Env {
	home, _ := os.UserHomeDir()
	return Env{GOOS: runtime.GOOS, Home: home, Getenv: os.Getenv}
}

// Default returns the built-in rules compiled for this machine.
var Default = sync.OnceValue(func() *Matcher {
	m, err := Compile(rulesJSON, HostEnv())
	if err != nil {
		// The embedded rules are checked by the tests, so this is a bug.
		panic(err)
	}
	return m
})

// dirRule is a directory-name rule with its optional confirmations.
type dirRule struct {
	tag     Tag
	markers matchSet
	inside  matchSet
}

// fileRule is a file-pattern rule with its optional conditions.
type fileRule struct {
	tag     Tag
	minSize int64
	parents map[string]bool
}

// matchSet holds names and "*.ext" patterns, folded as the matcher folds.
type matchSet struct {
	names map[string]bool
	exts  map[string]bool
}

func (s matchSet) empty() bool { return len(s.names) == 0 && len(s.exts) == 0 }

// Matcher is a compiled set of rules. It is safe for concurrent use.
type Matcher struct {
	rules []Rule
	// fold makes matching case-insensitive (Windows and macOS file systems).
	fold bool

	dirs      map[string][]dirRule // by name, for rules without Inside
	selfDirs  map[string][]dirRule // by name, for rules with Inside
	paths     map[string]map[string]Tag
	fileNames map[string][]fileRule
	fileExts  map[string][]fileRule
	archive   Tag // the extracted-archive heuristic, 0 if absent
}

// Rules returns the rules in tag order: Rules()[t-1] has tag t.
func (m *Matcher) Rules() []Rule { return m.rules }

// Rule returns the rule with tag t; ok is false for 0 and unknown tags.
func (m *Matcher) Rule(t Tag) (r Rule, ok bool) {
	if t == 0 || int(t) > len(m.rules) {
		return Rule{}, false
	}
	return m.rules[t-1], true
}

// Compile parses rules (the format of rules.json) for the given environment.
func Compile(data []byte, env Env) (*Matcher, error) {
	var files []ruleFile
	if err := json.Unmarshal(data, &files); err != nil {
		return nil, fmt.Errorf("parse rules: %w", err)
	}
	m := &Matcher{
		fold:      env.GOOS == "windows" || env.GOOS == "darwin",
		dirs:      map[string][]dirRule{},
		selfDirs:  map[string][]dirRule{},
		paths:     map[string]map[string]Tag{},
		fileNames: map[string][]fileRule{},
		fileExts:  map[string][]fileRule{},
	}
	seen := map[string]bool{}
	for i := range files {
		f := &files[i]
		if err := f.check(seen); err != nil {
			return nil, err
		}
		if !forOS(f.Match.OS, env.GOOS) {
			continue
		}
		f.Tag = Tag(len(m.rules) + 1)
		m.rules = append(m.rules, f.Rule)
		if err := m.add(f.Tag, &f.Match, env); err != nil {
			return nil, fmt.Errorf("rule %s: %w", f.ID, err)
		}
	}
	return m, nil
}

func (f *ruleFile) check(seen map[string]bool) error {
	switch {
	case f.ID == "" || f.Name == "" || f.Description == "":
		return fmt.Errorf("rule %q: id, name and description are required", f.ID)
	case seen[f.ID]:
		return fmt.Errorf("rule %q: duplicate id", f.ID)
	case f.Safety != Safe && f.Safety != Rebuildable && f.Safety != Review:
		return fmt.Errorf("rule %q: unknown safety %q", f.ID, f.Safety)
	}
	seen[f.ID] = true
	return nil
}

// forOS reports whether a rule restricted to oses applies on goos.
func forOS(oses []string, goos string) bool {
	if len(oses) == 0 {
		return true
	}
	for _, o := range oses {
		if o == goos || (o == "unix" && goos != "windows") {
			return true
		}
	}
	return false
}

func (m *Matcher) add(tag Tag, s *spec, env Env) error {
	if s.Heuristic != "" {
		if s.Heuristic != "extracted-archive" {
			return fmt.Errorf("unknown heuristic %q", s.Heuristic)
		}
		m.archive = tag
	}
	if err := m.addDirs(tag, s); err != nil {
		return err
	}
	for key, list := range s.Paths {
		if key != "windows" && key != "darwin" && key != "linux" && key != "unix" {
			return fmt.Errorf("unknown OS %q in paths", key)
		}
		if !forOS([]string{key}, env.GOOS) {
			continue
		}
		for _, p := range list {
			m.addPath(tag, p, env)
		}
	}
	return m.addFiles(tag, s)
}

func (m *Matcher) addDirs(tag Tag, s *spec) error {
	if len(s.Dirs) > 0 {
		// A directory recognized by its contents is matched while its own
		// listing is read, when its siblings are no longer at hand.
		if len(s.Markers) > 0 && len(s.Inside) > 0 {
			return errors.New("markers and inside cannot be combined")
		}
		markers, err := m.newSet(s.Markers)
		if err != nil {
			return err
		}
		inside, err := m.newSet(s.Inside)
		if err != nil {
			return err
		}
		r := dirRule{tag: tag, markers: markers, inside: inside}
		target := m.dirs
		if !inside.empty() {
			target = m.selfDirs
		}
		for _, d := range s.Dirs {
			k := m.key(d)
			target[k] = append(target[k], r)
		}
	}
	return nil
}

func (m *Matcher) addFiles(tag Tag, s *spec) error {
	if len(s.Files) > 0 {
		r := fileRule{tag: tag, minSize: s.MinSize}
		if len(s.Parents) > 0 {
			r.parents = map[string]bool{}
			for _, p := range s.Parents {
				r.parents[m.key(p)] = true
			}
		}
		for _, f := range s.Files {
			ext, isExt, err := parsePattern(f)
			if err != nil {
				return err
			}
			if isExt {
				m.fileExts[m.key(ext)] = append(m.fileExts[m.key(ext)], r)
			} else {
				m.fileNames[m.key(f)] = append(m.fileNames[m.key(f)], r)
			}
		}
	}
	return nil
}

// parsePattern accepts a plain name or "*.ext" (returned as ".ext").
func parsePattern(p string) (ext string, isExt bool, err error) {
	if strings.HasPrefix(p, "*.") && !strings.ContainsAny(p[2:], "*?[.") {
		return p[1:], true, nil
	}
	if p == "" || strings.ContainsAny(p, `*?[/\`) {
		return "", false, fmt.Errorf("unsupported pattern %q: use a name or *.ext", p)
	}
	return "", false, nil
}

func (m *Matcher) newSet(patterns []string) (matchSet, error) {
	s := matchSet{}
	for _, p := range patterns {
		ext, isExt, err := parsePattern(p)
		if err != nil {
			return s, err
		}
		if isExt {
			if s.exts == nil {
				s.exts = map[string]bool{}
			}
			s.exts[m.key(ext)] = true
		} else {
			if s.names == nil {
				s.names = map[string]bool{}
			}
			s.names[m.key(p)] = true
		}
	}
	return s, nil
}

// addPath registers an absolute path under its folded parent directory, so
// that a directory listing needs one lookup to find path rules for its
// entries. The first rule to claim a path keeps it.
func (m *Matcher) addPath(tag Tag, p string, env Env) {
	unset := false
	p = os.Expand(p, func(v string) string {
		val := env.Getenv(v)
		if val == "" {
			unset = true
		}
		return val
	})
	if strings.HasPrefix(p, "~") {
		if env.Home == "" {
			return
		}
		p = env.Home + p[1:]
	}
	if unset {
		return
	}
	p = filepath.Clean(filepath.FromSlash(p))
	parent, name := filepath.Dir(p), filepath.Base(p)
	if parent == p || !filepath.IsAbs(p) {
		return
	}
	children := m.paths[m.key(parent)]
	if children == nil {
		children = map[string]Tag{}
		m.paths[m.key(parent)] = children
	}
	if _, taken := children[m.key(name)]; !taken {
		children[m.key(name)] = tag
	}
}

// key folds s for use as a map key at compile time.
func (m *Matcher) key(s string) string {
	if m.fold {
		return strings.ToLower(s)
	}
	return s
}
