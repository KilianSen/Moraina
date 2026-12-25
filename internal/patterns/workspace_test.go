package patterns

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// tree writes files below root ("dir/" makes a folder) and returns root.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if name[len(name)-1] == '/' {
			if err := os.MkdirAll(p, 0o750); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestWorkspaceMembers checks that a package of a monorepo, which has no
// lockfile of its own, gets its node_modules called rebuildable when the
// workspace's root lists it as a member and has a lockfile or .git.
func TestWorkspaceMembers(t *testing.T) {
	pkg := ls("package.json", "node_modules/")
	for name, tc := range map[string]struct {
		files map[string]string
		dir   string
		want  string
	}{
		"npm workspaces": {map[string]string{
			"package.json": `{"workspaces": ["packages/*"]}`, "package-lock.json": "{}",
		}, "packages/a", "node-modules"},
		"yarn workspaces object": {map[string]string{
			"package.json": `{"workspaces": {"packages": ["apps/**"]}}`, "yarn.lock": "",
		}, "apps/web/site", "node-modules"},
		"git root instead of a lockfile": {map[string]string{
			"package.json": `{"workspaces": ["packages/*"]}`, ".git/": "",
		}, "packages/a", "node-modules"},
		"pnpm": {map[string]string{
			"pnpm-workspace.yaml": "# workspace\npackages:\n  - 'packages/*'\n  - \"!packages/private\" # not this one\ncatalog:\n  - x\n",
			"pnpm-lock.yaml":      "",
		}, "packages/a", "node-modules"},
		"pnpm exclusion": {map[string]string{
			"pnpm-workspace.yaml": "packages:\n  - 'packages/*'\n  - '!packages/private'\n", "pnpm-lock.yaml": "",
		}, "packages/private", "node-modules-unlocked"},
		"pnpm flow list": {map[string]string{
			"pnpm-workspace.yaml": "packages: [libs/*, 'tools/*']\n", "pnpm-lock.yaml": "",
		}, "tools/x", "node-modules"},
		"lerna default": {map[string]string{
			"lerna.json": `{"version": "1.0.0"}`, "package-lock.json": "{}",
		}, "packages/a", "node-modules"},
		"not a member": {map[string]string{
			"package.json": `{"workspaces": ["packages/*"]}`, "package-lock.json": "{}",
		}, "examples/a", "node-modules-unlocked"},
		"deeper than the glob": {map[string]string{
			"package.json": `{"workspaces": ["packages/*"]}`, "package-lock.json": "{}",
		}, "packages/a/fixtures/b", "node-modules-unlocked"},
		"root without lockfile or .git": {map[string]string{
			"package.json": `{"workspaces": ["packages/*"]}`,
		}, "packages/a", "node-modules-unlocked"},
		"no workspace": {map[string]string{
			"package.json": `{"name": "x"}`, "package-lock.json": "{}",
		}, "packages/a", "node-modules-unlocked"},
		"workspace above the repository": {map[string]string{
			"package.json": `{"workspaces": ["repo/packages/*"]}`, "package-lock.json": "{}",
			"repo/.git/": "",
		}, "repo/packages/a", "node-modules-unlocked"},
		"malformed package.json": {map[string]string{
			"package.json": `{"workspaces": `, "package-lock.json": "{}",
		}, "packages/a", "node-modules-unlocked"},
	} {
		t.Run(name, func(t *testing.T) {
			root := tree(t, tc.files)
			dir := filepath.Join(root, filepath.FromSlash(tc.dir))
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			m := compile(t, runtime.GOOS)
			assertTags(t, matched(t, m, dir, pkg), map[string]string{"node_modules": tc.want})
		})
	}
}

// TestAncestorGitignore checks that build output ignored by a .gitignore
// up the tree (a monorepo's "dist" at its root) counts as generated, as
// Git sees it: only inside a repository, only patterns that ignore the
// folder itself, the last matching line and the deepest file winning.
func TestAncestorGitignore(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"name at the root":         {map[string]string{".git/": "", ".gitignore": "node_modules\ndist\n"}, "build-output"},
		"dir pattern":              {map[string]string{".git/": "", ".gitignore": "dist/\n"}, "build-output"},
		"any depth":                {map[string]string{".git/": "", ".gitignore": "**/dist\n"}, "build-output"},
		"path glob":                {map[string]string{".git/": "", ".gitignore": "packages/*/dist\n"}, "build-output"},
		"other path":               {map[string]string{".git/": "", ".gitignore": "apps/*/dist\n"}, "build-folder"},
		"rooted at the root":       {map[string]string{".git/": "", ".gitignore": "/dist\n"}, "build-folder"},
		"contents only":            {map[string]string{".git/": "", ".gitignore": "dist/*\n"}, "build-folder"},
		"not a repository":         {map[string]string{".gitignore": "dist\n"}, "build-folder"},
		"negated at the root":      {map[string]string{".git/": "", ".gitignore": "dist\n!dist\n"}, "build-folder"},
		"negated deeper":           {map[string]string{".git/": "", ".gitignore": "dist\n", "packages/a/.gitignore": "!dist\n"}, "build-folder"},
		"negated, then re-ignored": {map[string]string{".git/": "", ".gitignore": "!dist\n", "packages/.gitignore": "dist\n"}, "build-output"},
		"middle folder's file":     {map[string]string{".git/": "", "packages/.gitignore": "dist\n"}, "build-output"},
		"above the repository":     {map[string]string{".gitignore": "dist\n", "packages/.git/": ""}, "build-folder"},
		"worktree .git file":       {map[string]string{".git": "gitdir: elsewhere", ".gitignore": "dist\n"}, "build-output"},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"packages/a/package.json": "{}"}
			maps.Copy(files, tc.files)
			root := tree(t, files)
			dir := filepath.Join(root, "packages", "a")
			m := compile(t, runtime.GOOS)
			l := ls("package.json", "dist/")
			if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err == nil {
				l = ls("package.json", ".gitignore", "dist/")
			}
			assertTags(t, matched(t, m, dir, l), map[string]string{"dist": tc.want})
		})
	}
}

func TestGlobMatch(t *testing.T) {
	for _, tc := range []struct {
		pat, name string
		want      bool
	}{
		{"packages/*", "packages/a", true},
		{"packages/*", "packages/a/b", false},
		{"packages/**", "packages/a/b", true},
		{"packages/**", "packages", true},
		{"**/dist", "dist", true},
		{"**/dist", "a/b/dist", true},
		{"a/**/b", "a/b", true},
		{"a/**/b", "a/x/y/b", true},
		{"a/[", "a/[", false},
		{"apps/web-?", "apps/web-1", true},
	} {
		if got := globMatch(tc.pat, tc.name); got != tc.want {
			t.Errorf("globMatch(%q, %q) = %v, want %v", tc.pat, tc.name, got, tc.want)
		}
	}
}

// TestDriveAliases checks that a scan through a subst or network drive
// meets the rules of the place the drive stands for, and that a rule path
// spelled with such a drive matches the place too.
func TestDriveAliases(t *testing.T) {
	aliases := map[string]string{"S:": `C:\Users\me`, "P:": `C:\Program Files`, "Z:": `\\server\share`}
	te := testEnv["windows"]
	env := Env{
		GOOS: "windows", Home: te.home, Getenv: func(v string) string { return te.vars[v] },
		DriveAlias: func(p string) string {
			if len(p) >= 2 {
				if root, ok := aliases[strings.ToUpper(p[:2])]; ok {
					return root + p[2:]
				}
			}
			return ""
		},
	}
	m, err := Compile(rulesJSON, env)
	if err != nil {
		t.Fatal(err)
	}
	assertTags(t, matched(t, m, `S:\AppData\Local`, ls("Temp/", "npm-cache/", "photos/")),
		map[string]string{"Temp": "os-temp", "npm-cache": "npm-cache"})
	if got := m.id(m.MatchPath(`s:\AppData\Local\Temp`)); got != "os-temp" {
		t.Errorf("MatchPath through a subst drive = %q, want os-temp", got)
	}
	if !m.InSoftware(`P:\Vendor\App\resources`) {
		t.Error("a folder of Program Files through a subst drive is not software")
	}
	// A project in Program Files, seen through the alias, is not one.
	if got := matched(t, m, `P:\Vendor\App`, ls("package.json", "package-lock.json", "node_modules/")); len(got) != 0 {
		t.Errorf("project rule matched inside software through an alias: %v", got)
	}
	if got := matched(t, m, `Z:\AppData\Local`, ls("Temp/")); len(got) != 0 {
		t.Errorf("a network share's folder matched a local rule path: %v", got)
	}

	// A rule path spelled with the alias (%LOCALAPPDATA% on S:) matches
	// the place under its own name too.
	env.Getenv = func(v string) string {
		if v == "LOCALAPPDATA" {
			return `S:\AppData\Local`
		}
		return te.vars[v]
	}
	if m, err = Compile(rulesJSON, env); err != nil {
		t.Fatal(err)
	}
	assertTags(t, matched(t, m, `C:\Users\me\AppData\Local`, ls("npm-cache/")), map[string]string{"npm-cache": "npm-cache"})
}
