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
	"slices"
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
	// ContentsOnly is set for folders that must stay while their contents
	// go (Temp, Windows Update downloads, crash dump folders): clean up by
	// emptying a matched directory, never by removing it. It does not
	// apply to file matches.
	ContentsOnly bool `json:"contentsOnly"`
	// NoTrash marks matches that must not be moved to the trash at all,
	// only cleaned up with the rule's Command or the steps its
	// Description gives (virtual disks, Docker data, the Recycle Bin).
	NoTrash bool `json:"noTrash"`
	// OlderThanDays, with ContentsOnly, limits emptying the folder to the
	// entries untouched for that many days (temp folders: what was written
	// in the last days may belong to a running installer or program).
	OlderThanDays uint16 `json:"olderThanDays"`
	// User marks a rule from the user's own rules file.
	User bool `json:"user,omitempty"`
}

// spec is how a rule matches. A rule matches an entry if any of its kinds
// (dirs, paths, childrenOf, files, heuristic) matches.
type spec struct {
	// OS restricts the rule to these GOOS values ("unix" = linux and darwin).
	OS []string `json:"os"`
	// Dirs are directory names. Markers, if given, must exist beside the
	// directory (a name or "*.ext"), and so must one of Evidence, if given.
	// Inside, if given, must exist in it; combined with Inside, Markers are
	// looked up in the parent directory on disk.
	Dirs     []string `json:"dirs"`
	Markers  []string `json:"markers"`
	Evidence []string `json:"evidence"`
	Inside   []string `json:"inside"`
	// Project rules recognize parts of a software project (dependencies,
	// build output). They never match inside installed software, package
	// stores or IDE plugins, which look like projects but are not
	// rebuildable by the user (see appTree).
	Project bool `json:"project"`
	// Gitignored requires Git to ignore the directory as a whole, as
	// evidence that it is generated: the .gitignore beside it lists it, or
	// one up the tree to the repository's root does (ancestorIgnores).
	Gitignored bool `json:"gitignored"`
	// Workspace lets Evidence be at the root of a workspace (monorepo)
	// whose members include the directory's project, up the tree to the
	// repository's root (inWorkspace).
	Workspace bool `json:"workspace"`
	// Paths are absolute paths per OS key (windows, darwin, linux, unix) of
	// files or directories. "~" is the home directory and ${VAR} expands an
	// environment variable (the first element of a path list); a path with
	// an unset variable is dropped.
	Paths map[string][]string `json:"paths"`
	// ChildrenOf are directories, keyed and expanded like Paths, whose
	// every entry matches unless a more specific rule claims it.
	ChildrenOf map[string][]string `json:"childrenOf"`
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
	// Aliases, if set, returns other spellings of an absolute path (symlinks
	// resolved, short names expanded) that are registered too.
	Aliases func(string) []string
	// DriveAlias, if set, returns what a Windows drive letter that stands
	// for another place (a subst or network drive) at the start of an
	// absolute path is: the path spelled without it, "" if the drive is no
	// alias. Rule paths are registered in both spellings, and a folder a
	// scan reads through such a drive is matched as the place it stands
	// for.
	DriveAlias func(string) string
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
	tag        Tag
	markers    matchSet
	evidence   matchSet
	inside     matchSet
	project    bool
	gitignored bool
	workspace  bool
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
	os    osPath
	// fold makes matching case-insensitive (Windows and macOS file systems).
	fold bool

	dirs      map[string][]dirRule // by name, for rules without Inside
	selfDirs  map[string][]dirRule // by name, for rules with Inside
	paths     map[string]map[string]Tag
	childOf   map[string]Tag // by folded directory
	fileNames map[string][]fileRule
	fileExts  map[string][]fileRule
	archive   Tag // the extracted-archive heuristic, 0 if absent

	app appTree
	// alias is Env.DriveAlias, nil if unset or not for Windows.
	alias func(string) string

	// infos caches what the conditions that look up the tree read.
	infos dirInfos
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
	if env.Getenv == nil {
		env.Getenv = func(string) string { return "" }
	}
	m := &Matcher{
		os:        osPath{windows: env.GOOS == "windows"},
		fold:      env.GOOS == "windows" || env.GOOS == "darwin",
		dirs:      map[string][]dirRule{},
		selfDirs:  map[string][]dirRule{},
		paths:     map[string]map[string]Tag{},
		childOf:   map[string]Tag{},
		fileNames: map[string][]fileRule{},
		fileExts:  map[string][]fileRule{},
	}
	if m.os.windows {
		m.alias = env.DriveAlias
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
		f.Command = expandCommand(f.Command, env)
		m.rules = append(m.rules, f.Rule)
		if err := m.add(f.Tag, &f.Match, env); err != nil {
			return nil, fmt.Errorf("rule %s: %w", f.ID, err)
		}
	}
	m.app = m.newAppTree(env)
	return m, nil
}

// drivePlaceholder in a command stands for the drive letters of the
// matches it cleans up (the Recycle Bin of each drive); CommandFor fills it
// in.
const drivePlaceholder = "${DriveLetter}"

// CommandFor returns the rule's command for cleaning up the matches at
// paths: ${DriveLetter} becomes their drive letters ("C" or "C, D", a
// PowerShell list). It returns "" if the command needs drive letters and
// no path has one.
func (r *Rule) CommandFor(paths []string) string {
	if !strings.Contains(r.Command, drivePlaceholder) {
		return r.Command
	}
	var letters []string
	for _, p := range paths {
		if len(p) >= 2 && p[1] == ':' && ('a' <= p[0]|0x20 && p[0]|0x20 <= 'z') {
			if l := strings.ToUpper(p[:1]); !slices.Contains(letters, l) {
				letters = append(letters, l)
			}
		}
	}
	if len(letters) == 0 {
		return ""
	}
	slices.Sort(letters)
	return strings.ReplaceAll(r.Command, drivePlaceholder, strings.Join(letters, ", "))
}

// expandCommand fills in ${SystemDrive}, so that Windows commands name the
// system drive rather than assuming C:. ${DriveLetter} is left for
// CommandFor.
func expandCommand(cmd string, env Env) string {
	if !strings.Contains(cmd, "${SystemDrive}") {
		return cmd
	}
	drive := env.Getenv("SystemDrive")
	if root := env.Getenv("SystemRoot"); drive == "" && len(root) >= 2 && root[1] == ':' {
		drive = root[:2]
	}
	if drive == "" {
		drive = "C:"
	}
	return strings.ReplaceAll(cmd, "${SystemDrive}", drive)
}

func (f *ruleFile) check(seen map[string]bool) error {
	switch {
	case f.ID == "" || f.Name == "" || f.Description == "":
		return fmt.Errorf("rule %q: id, name and description are required", f.ID)
	case seen[f.ID]:
		return fmt.Errorf("rule %q: duplicate id", f.ID)
	case f.Safety != Safe && f.Safety != Rebuildable && f.Safety != Review:
		return fmt.Errorf("rule %q: unknown safety %q", f.ID, f.Safety)
	case f.OlderThanDays > 0 && !f.ContentsOnly:
		return fmt.Errorf("rule %q: olderThanDays needs contentsOnly", f.ID)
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
	if err := m.addPaths(tag, s.Paths, env, false); err != nil {
		return err
	}
	if err := m.addPaths(tag, s.ChildrenOf, env, true); err != nil {
		return err
	}
	return m.addFiles(tag, s)
}

func (m *Matcher) addPaths(tag Tag, byOS map[string][]string, env Env, children bool) error {
	for key, list := range byOS {
		if key != "windows" && key != "darwin" && key != "linux" && key != "unix" {
			return fmt.Errorf("unknown OS %q in paths", key)
		}
		if !forOS([]string{key}, env.GOOS) {
			continue
		}
		for _, p := range list {
			for _, abs := range m.expand(p, env) {
				if children {
					if _, taken := m.childOf[m.key(abs)]; !taken {
						m.childOf[m.key(abs)] = tag
					}
					continue
				}
				m.addPath(tag, abs)
			}
		}
	}
	return nil
}

func (m *Matcher) addDirs(tag Tag, s *spec) error {
	if len(s.Dirs) == 0 {
		return nil
	}
	if len(s.Inside) > 0 && (len(s.Evidence) > 0 || s.Gitignored) {
		// A directory recognized by its contents is matched while its own
		// listing is read, when its siblings are no longer at hand.
		return errors.New("inside cannot be combined with evidence or gitignored")
	}
	if s.Workspace && len(s.Evidence) == 0 {
		return errors.New("workspace needs evidence")
	}
	var r dirRule
	var err error
	r.tag, r.project, r.gitignored, r.workspace = tag, s.Project, s.Gitignored, s.Workspace
	if r.markers, err = m.newSet(s.Markers); err != nil {
		return err
	}
	if r.evidence, err = m.newSet(s.Evidence); err != nil {
		return err
	}
	if r.inside, err = m.newSet(s.Inside); err != nil {
		return err
	}
	target := m.dirs
	if !r.inside.empty() {
		target = m.selfDirs
	}
	for _, d := range s.Dirs {
		k := m.key(d)
		target[k] = append(target[k], r)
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

// expand expands "~" and ${VAR} in the rule path p and returns it cleaned
// for the target OS, followed by its aliases; nil if a variable is unset or
// the result is not absolute.
func (m *Matcher) expand(p string, env Env) []string {
	unset := false
	p = os.Expand(p, func(v string) string {
		val := env.Getenv(v)
		if i := strings.IndexByte(val, m.listSep()); i >= 0 {
			val = val[:i] // GOPATH and friends may be lists
		}
		if val == "" {
			unset = true
		}
		return val
	})
	if strings.HasPrefix(p, "~") {
		if env.Home == "" {
			return nil
		}
		p = env.Home + p[1:]
	}
	if unset {
		return nil
	}
	p, abs := m.os.clean(p)
	if !abs {
		return nil
	}
	out := []string{p}
	if c := m.canonical(p); c != p {
		out = append(out, c)
	}
	if env.Aliases != nil {
		for _, a := range env.Aliases(p) {
			if a, abs := m.os.clean(a); abs && !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
	}
	return out
}

func (m *Matcher) listSep() byte {
	if m.os.windows {
		return ';'
	}
	return ':'
}

// addPath registers the clean absolute path p under its folded parent
// directory, so that a directory listing needs one lookup to find path
// rules for its entries. The first rule to claim a path keeps it.
func (m *Matcher) addPath(tag Tag, p string) {
	parent, name, ok := m.os.split(p)
	if !ok {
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
