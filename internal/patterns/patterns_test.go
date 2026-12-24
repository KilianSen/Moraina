package patterns

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// listing is a fake directory listing: names ending in "/" are directories.
type listing []struct {
	name string
	size int64
}

func ls(names ...string) listing {
	l := make(listing, len(names))
	for i, n := range names {
		l[i].name = n
	}
	return l
}

func (l listing) Len() int          { return len(l) }
func (l listing) Name(i int) string { return strings.TrimSuffix(l[i].name, "/") }
func (l listing) IsDir(i int) bool  { return strings.HasSuffix(l[i].name, "/") }
func (l listing) Size(i int) int64  { return l[i].size }

func (m *Matcher) id(t Tag) string {
	r, _ := m.Rule(t)
	return r.ID
}

// testEnv is a typical machine per OS. Paths are spelled for that OS, which
// the matcher handles on any host.
var testEnv = map[string]struct {
	home string
	vars map[string]string
}{
	"windows": {`C:\Users\me`, map[string]string{
		"LOCALAPPDATA": `C:\Users\me\AppData\Local`,
		"APPDATA":      `C:\Users\me\AppData\Roaming`,
		"TEMP":         `C:\Users\me\AppData\Local\Temp`,
		"SystemRoot":   `C:\Windows`,
		"ProgramFiles": `C:\Program Files`,
		"ProgramData":  `C:\ProgramData`,
	}},
	"linux":  {"/home/me", nil},
	"darwin": {"/Users/me", map[string]string{"TMPDIR": "/var/folders/xy/abc/T/"}},
}

// p joins parts below the test home directory of goos ("" parts are
// skipped); a first part starting with "/" or a drive is absolute instead.
func p(goos string, parts ...string) string {
	sep := "/"
	if goos == "windows" {
		sep = `\`
	}
	base := testEnv[goos].home
	if len(parts) > 0 && (strings.HasPrefix(parts[0], "/") || strings.Contains(parts[0], ":")) {
		base, parts = parts[0], parts[1:]
	}
	return strings.TrimSuffix(base, sep) + sep + strings.Join(parts, sep)
}

func compileEnv(t testing.TB, goos string, vars map[string]string) *Matcher {
	t.Helper()
	te := testEnv[goos]
	env := Env{GOOS: goos, Home: te.home, Getenv: func(v string) string {
		if val, ok := vars[v]; ok {
			return val
		}
		return te.vars[v]
	}}
	m, err := Compile(rulesJSON, env)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func compile(t testing.TB, goos string) *Matcher { return compileEnv(t, goos, nil) }

// matched returns the rule ID per entry name, for entries that matched.
func matched(t *testing.T, m *Matcher, dir string, l listing) map[string]string {
	t.Helper()
	self, tags := m.Match(dir, l)
	if self != 0 {
		t.Fatalf("Match(%s) tagged the directory itself as %s", dir, m.id(self))
	}
	out := map[string]string{}
	for i, tag := range tags {
		if tag != 0 {
			out[l.Name(i)] = m.id(tag)
		}
	}
	return out
}

func assertTags(t *testing.T, got, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("tags = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("tags = %v, want %v", got, want)
		}
	}
}

func rule(t *testing.T, m *Matcher, id string) Rule {
	t.Helper()
	for _, r := range m.Rules() {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no rule %s", id)
	return Rule{}
}

func TestEmbeddedRules(t *testing.T) {
	for _, goos := range []string{"windows", "linux", "darwin"} {
		m := compile(t, goos)
		if len(m.Rules()) < 30 {
			t.Errorf("%s: only %d rules", goos, len(m.Rules()))
		}
		for i, r := range m.Rules() {
			if r.Tag != Tag(i+1) {
				t.Errorf("%s: rule %s has tag %d, want %d", goos, r.ID, r.Tag, i+1)
			}
			if strings.Contains(strings.ReplaceAll(r.Command, drivePlaceholder, ""), "${") {
				t.Errorf("%s: rule %s has an unexpanded command %q", goos, r.ID, r.Command)
			}
		}
	}
	if Default() == nil {
		t.Fatal("no default matcher")
	}
}

func TestMarkers(t *testing.T) {
	m := compile(t, "linux")
	got := matched(t, m, p("linux", "src", "app"), ls(
		"node_modules/", "package.json", "package-lock.json", "target/", "build/", "bin/", "obj/", "app.csproj",
		"__pycache__/", ".next/",
	))
	assertTags(t, got, map[string]string{
		"node_modules": "node-modules", "build": "build-folder", "bin": "dotnet-build", "obj": "dotnet-build",
		"__pycache__": "python-caches", ".next": "js-framework-cache",
	})

	// Without a marker, generic names are left alone, and a file named like
	// a matched directory is not a directory.
	got = matched(t, m, p("linux", "src", "lib"), ls("node_modules/", "build/", "bin/", "target", "notes.txt"))
	assertTags(t, got, map[string]string{})

	got = matched(t, m, p("linux", "src", "crate"), ls("target/", "Cargo.toml"))
	assertTags(t, got, map[string]string{"target": "rust-target"})
	got = matched(t, m, p("linux", "src", "java"), ls("target/", "pom.xml"))
	assertTags(t, got, map[string]string{"target": "maven-target"})
}

func TestProjectEvidence(t *testing.T) {
	m := compile(t, "windows")
	dir := p("windows", "projects", "web")

	// node_modules and dist count as rebuildable only beside a lockfile or a
	// Git repository; npm packages never ship lockfiles.
	for _, evidence := range []string{"package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb", ".git/"} {
		got := matched(t, m, dir, ls("package.json", evidence, "node_modules/", "dist/"))
		assertTags(t, got, map[string]string{"node_modules": "node-modules", "dist": "dist-output"})
	}
	got := matched(t, m, dir, ls("package.json", "node_modules/", "dist/", "out/"))
	assertTags(t, got, map[string]string{"node_modules": "node-modules-unlocked", "dist": "build-folder", "out": "build-folder"})

	// build and out need the .gitignore to call them generated, even with
	// a lockfile (electron-builder icons, Dockerfiles live in build/).
	got = matched(t, m, dir, ls("package.json", "package-lock.json", ".git/", "build/", "out/"))
	assertTags(t, got, map[string]string{"build": "build-folder", "out": "build-folder"})
}

// TestSoftwareIsNotAProject checks that runtime files of installed software,
// which look like projects, get no project label: these are the false
// positives found on real machines.
func TestSoftwareIsNotAProject(t *testing.T) {
	projectish := ls("package.json", "package-lock.json", ".git/", ".gitignore", "build/", "dist/", "out/",
		"node_modules/", "target/", "Cargo.toml", "bin/", "obj/", "x.csproj", ".next/", ".gradle/", "build.gradle", ".terraform/")
	cases := map[string][]string{
		"windows": {
			p("windows", "AppData", "Local", "Programs", "Comfy Desktop", "resources", "app.asar.unpacked", "node_modules", "node-pty"),
			p("windows", "AppData", "Local", "Autodesk", "webdeploy", "production", "c657", "FremontJsLib", "node_modules", "better-sqlite3"),
			p("windows", "AppData", "Local", "Programs", "PyCharm", "plugins", "chromeConnect", "chrome-devtools-mcp"),
			p("windows", "AppData", "Roaming", "JetBrains", "WebStorm2026.3", "plugins", "vuejs-plugin"),
			p("windows", "AppData", "Local", "Discord", "app-1.0.9275", "modules", "discord_voice-1", "discord_voice"),
			p("windows", ".vscode", "extensions", "ms-python.python-2026.1.0"),
			p("windows", ".cache", "pkg", "24e5c2ab", "winusb-driver-generator"),
			p("windows", `C:\Program Files`, "App", "resources", "app"),
			p("windows", `D:\Program Files (x86)`, "Game", "ui"),
			p("windows", "AppData", "Local", "Temp", "unpacked", "node_modules", "foo"),
			p("windows", "projects", "web", "node_modules", "foo"),
			p("windows", "go", "pkg", "mod", "github.com", "x", "y@v1.0.0"),
			p("windows", ".lmstudio", "extensions", "plugins", "lmstudio", "rag-v1"),
			p("windows", ".ollama", "x"),
			p("windows", ".continue", "index", "x"),
		},
		"linux": {
			"/opt/Visual Studio Code/resources/app",
			"/usr/lib/node_modules/npm",
			p("linux", ".local", "share", "JetBrains", "Toolbox", "apps", "x"),
			p("linux", ".vscode-server", "extensions", "x"),
			p("linux", ".cargo", "registry", "src", "index", "ring-0.17"),
			p("linux", "src", "app", "vendor", "pkg"),
		},
		"darwin": {
			"/Applications/Foo.app/Contents/Resources/app",
			p("darwin", "Applications", "Bar", "x"),
			p("darwin", "Library", "Application Support", "Code", "User", "globalStorage", "x"),
			p("darwin", "src", "Tool.app", "Contents"),
			// LM Studio installs plugins with their node_modules in its home.
			p("darwin", ".lmstudio", "extensions", "plugins", "lmstudio", "js-code-sandbox"),
		},
	}
	for goos, dirs := range cases {
		m := compile(t, goos)
		for _, dir := range dirs {
			got := matched(t, m, dir, projectish)
			for name, id := range got {
				if r := rule(t, m, id); r.Category == "build-output" || r.Category == "dependencies" {
					t.Errorf("%s: %s in %s tagged %s", goos, name, dir, id)
				}
			}
		}
	}

	// A project unpacked into the temp folder (inside AppData) is a project.
	m := compile(t, "windows")
	got := matched(t, m, p("windows", "AppData", "Local", "Temp", "proj"), ls("package.json", "yarn.lock", "node_modules/"))
	assertTags(t, got, map[string]string{"node_modules": "node-modules"})
	got = matched(t, m, p("windows", "projects", "crate"), ls("Cargo.toml", "target/"))
	assertTags(t, got, map[string]string{"target": "rust-target"})
}

func TestGitignore(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "# output\n/build/\nout\n!keep\nlib/*.js\n")
	m := compileEnv(t, runtime.GOOS, nil)
	got := matched(t, m, root, ls("package.json", ".gitignore", "build/", "out/", "dist/", "lib/"))
	assertTags(t, got, map[string]string{"build": "build-output", "out": "build-output", "dist": "build-folder"})

	// A negation keeps files below build in Git: build is not all
	// generated (the repro: build/* with !build/icons/). Only a folder
	// ignored as a whole cannot have anything brought back inside it.
	for content, want := range map[string]map[string]string{
		"build/*\n!build/icons/\n":   {"build": "build-folder", "out": "build-folder"},
		"build/**\n!/build/icons\n":  {"build": "build-folder", "out": "build-folder"},
		"build/*\nout/\n!.gitkeep\n": {"build": "build-folder", "out": "build-output"},
		"build/*\nout/\n!**/x.png\n": {"build": "build-folder", "out": "build-output"},
		"/build/\n!build/icons/\n":   {"build": "build-output", "out": "build-folder"},
		"build\nout\n!build\n":       {"build": "build-folder", "out": "build-output"},
		"build/\nout/\n!/b*\n":       {"build": "build-folder", "out": "build-output"},
		"build/*\nout/*\n!src/x\n":   {"build": "build-output", "out": "build-output"},
	} {
		write(".gitignore", content)
		got = matched(t, m, root, ls("package.json", ".gitignore", "build/", "out/"))
		if len(got) != len(want) || got["build"] != want["build"] || got["out"] != want["out"] {
			t.Errorf("with %q: tags = %v, want %v", content, got, want)
		}
	}

	// Where names ignore case, so does a negation (as Git does there): a
	// folder listed as Build/* whose contents !build/icons/ brings back is
	// not all generated.
	if m.fold {
		for content, want := range map[string]string{
			"Build/*\n!build/icons/\n": "build-folder",
			"BUILD/\n":                 "build-output",
			"build/\n!BUILD\n":         "build-folder",
		} {
			write(".gitignore", content)
			if got := matched(t, m, root, ls("package.json", ".gitignore", "build/")); got["build"] != want {
				t.Errorf("with %q: build = %q, want %q", content, got["build"], want)
			}
		}
	}

	// Without a .gitignore beside it, build stays a "review" match.
	got = matched(t, m, root, ls("package.json", "build/"))
	assertTags(t, got, map[string]string{"build": "build-folder"})

	for line, want := range map[string]string{
		"build": "build", "/build": "build", "build/": "build", "**/dist": "dist", "out/*": "out", "out/**": "out",
		"": "", "# build": "", "!build": "", "*.log": "", "src/build": "", "  dist  ": "dist",
	} {
		if got := gitignoreName(line); got != want {
			t.Errorf("gitignoreName(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestVenv(t *testing.T) {
	root := t.TempDir()
	mk := func(parts ...string) string {
		t.Helper()
		path := filepath.Join(append([]string{root}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return filepath.Dir(path)
	}
	mk("proj", "pyproject.toml")
	project := mk("proj", ".venv", "pyvenv.cfg")
	app := mk("GenAiWorker", "venv", "pyvenv.cfg")
	mk("JetBrains", "tool", "requirements.txt")
	plugin := mk("JetBrains", "tool", ".venv", "pyvenv.cfg")

	m := compileEnv(t, runtime.GOOS, nil)
	venv := ls("pyvenv.cfg", "Lib/", "Scripts/")
	for dir, want := range map[string]string{project: "python-venv", app: "python-venv-other", plugin: "python-venv-other"} {
		if self, _ := m.Match(dir, venv); m.id(self) != want {
			t.Errorf("%s: self = %q, want %q", dir, m.id(self), want)
		}
	}
	if self, _ := m.Match(filepath.Join(root, "proj", "venv"), ls("lib/")); self != 0 {
		t.Fatalf("venv without pyvenv.cfg: self = %q", m.id(self))
	}
	if r := rule(t, m, "python-venv-other"); r.Safety != Review {
		t.Fatalf("app venv safety = %s", r.Safety)
	}
}

func TestBrowserCache(t *testing.T) {
	m := compile(t, "linux")
	for _, inside := range []listing{ls("Cache_Data/"), ls("index", "data_0", "data_1", "f_000001")} {
		if self, _ := m.Match(p("linux", ".config", "chromium", "Default", "Cache"), inside); m.id(self) != "browser-cache" {
			t.Fatalf("Chromium cache %v: self = %q", inside, m.id(self))
		}
	}
}

func TestPaths(t *testing.T) {
	m := compile(t, "windows")
	local := p("windows", "AppData", "Local")
	got := matched(t, m, local, ls("Temp/", "npm-cache/", "go-build/", "Other/"))
	assertTags(t, got, map[string]string{"Temp": "os-temp", "npm-cache": "npm-cache", "go-build": "go-build-cache"})

	got = matched(t, m, p("windows", ".cache"), ls("huggingface/", "torch/", "pip/"))
	assertTags(t, got, map[string]string{"torch": "torch-cache"})

	// The same name elsewhere is not a match.
	assertTags(t, matched(t, m, `D:\data`, ls("Temp/", "npm-cache/")), map[string]string{})

	if got := m.id(m.MatchPath(local + `\Temp`)); got != "os-temp" {
		t.Fatalf("MatchPath(Temp) = %q", got)
	}
	if got := m.id(m.MatchPath("c:/users/me/appdata/local/temp/")); got != "os-temp" {
		t.Fatalf("MatchPath(temp, slashes and lower case) = %q", got)
	}
	if m.MatchPath(`C:\`) != 0 || m.MatchPath("relative") != 0 {
		t.Fatal("MatchPath(root) matched")
	}

	// Rules for other systems are not compiled in.
	lin := compile(t, "linux")
	assertTags(t, matched(t, lin, p("linux", ".cache"), ls("pip/", "uv/")), map[string]string{"pip": "pip-cache", "uv": "uv-cache"})
	assertTags(t, matched(t, lin, local, ls("Temp/")), map[string]string{})
	assertTags(t, matched(t, lin, "/vm", ls("ext4.vhdx")), map[string]string{"ext4.vhdx": "vm-disk"})
	if lin.MatchPath("/") != 0 {
		t.Fatal("MatchPath(/) matched")
	}
}

func TestTemp(t *testing.T) {
	win := compile(t, "windows")
	got := matched(t, win, `C:\Windows`, ls("Temp/", "System32/"))
	assertTags(t, got, map[string]string{"Temp": "os-temp"})
	if r := rule(t, win, "os-temp"); r.Safety != Safe || !r.ContentsOnly {
		t.Fatalf("Windows temp = %+v", r)
	}

	lin := compile(t, "linux")
	assertTags(t, matched(t, lin, "/", ls("tmp/", "home/")), map[string]string{"tmp": "unix-temp"})
	assertTags(t, matched(t, lin, "/var", ls("tmp/", "lib/", "cache/")), map[string]string{"tmp": "unix-temp"})
	if r := rule(t, lin, "unix-temp"); r.Safety != Review || !r.ContentsOnly || !strings.Contains(r.Description, "socket") {
		t.Fatalf("unix temp = %+v", r)
	}
	if lin.id(lin.MatchPath("/tmp")) != "unix-temp" {
		t.Fatal("MatchPath(/tmp) did not match")
	}
	assertTags(t, matched(t, lin, "/var/lib", ls("docker/", "apt/")), map[string]string{"docker": "docker-data"})
	assertTags(t, matched(t, lin, "/var/cache/apt", ls("archives/", "pkgcache.bin")), map[string]string{"archives": "apt-cache"})

	mac := compile(t, "darwin")
	assertTags(t, matched(t, mac, "/var/folders/xy/abc", ls("T/", "C/")), map[string]string{"T": "unix-temp"})
}

func TestCrashDumps(t *testing.T) {
	m := compile(t, "windows")
	assertTags(t, matched(t, m, p("windows", "AppData", "Local"), ls("CrashDumps/")), map[string]string{"CrashDumps": "crash-dumps"})
	assertTags(t, matched(t, m, `C:\Windows`, ls("Minidump/", "MEMORY.DMP")),
		map[string]string{"Minidump": "crash-dumps", "MEMORY.DMP": "crash-dumps"})
	ff := p("windows", "AppData", "Roaming", "Mozilla", "Firefox", "Profiles", "x.default", "minidumps")
	assertTags(t, matched(t, m, ff, ls("a.dmp")), map[string]string{"a.dmp": "crash-dumps"})

	// A .dmp elsewhere may be a database export: review, never "safe".
	got := matched(t, m, `D:\oracle\export`, ls("FULL.DMP", "app.mdmp", "notes.txt"))
	assertTags(t, got, map[string]string{"FULL.DMP": "dump-files", "app.mdmp": "dump-files"})
	if r := rule(t, m, "dump-files"); r.Safety != Review {
		t.Fatalf("dump-files safety = %s", r.Safety)
	}
	if !rule(t, m, "crash-dumps").ContentsOnly {
		t.Fatal("crash-dumps is not contentsOnly")
	}
}

func TestGradle(t *testing.T) {
	m := compile(t, "linux")
	// The Gradle home holds gradle.properties (signing keys, credentials)
	// and init scripts: only its caches match.
	assertTags(t, matched(t, m, p("linux"), ls(".gradle/", ".bashrc")), map[string]string{})
	got := matched(t, m, p("linux", ".gradle"), ls("caches/", "wrapper/", "gradle.properties", "init.d/", "daemon/"))
	assertTags(t, got, map[string]string{"caches": "gradle-cache"})
	assertTags(t, matched(t, m, p("linux", ".gradle", "wrapper"), ls("dists/")), map[string]string{"dists": "gradle-cache"})

	got = matched(t, m, p("linux", "src", "android"), ls(".gradle/", "settings.gradle.kts", "app/"))
	assertTags(t, got, map[string]string{".gradle": "gradle"})
	assertTags(t, matched(t, m, p("linux", "src", "other"), ls(".gradle/")), map[string]string{})

	custom := compileEnv(t, "linux", map[string]string{"GRADLE_USER_HOME": "/data/gradle"})
	assertTags(t, matched(t, custom, "/data/gradle", ls("caches/", "gradle.properties")), map[string]string{"caches": "gradle-cache"})
}

func TestHuggingFace(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		m := compile(t, goos)
		got := matched(t, m, p(goos, ".cache", "huggingface"), ls("hub/", "datasets/", "token", "stored_tokens", "xet/"))
		assertTags(t, got, map[string]string{"hub": "huggingface-cache", "datasets": "huggingface-cache"})
	}
	m := compileEnv(t, "linux", map[string]string{"HF_HOME": "/models/hf"})
	assertTags(t, matched(t, m, "/models/hf", ls("hub/", "token")), map[string]string{"hub": "huggingface-cache"})
}

func TestEnvOverrides(t *testing.T) {
	m := compileEnv(t, "linux", map[string]string{
		"XDG_CACHE_HOME":   "/xdg",
		"GOPATH":           "/gp1:/gp2",
		"CARGO_HOME":       "/opt/cargo",
		"npm_config_cache": "/npm",
	})
	assertTags(t, matched(t, m, "/xdg", ls("pip/", "uv/", "go-build/", "yarn/", "other/")), map[string]string{
		"pip": "pip-cache", "uv": "uv-cache", "go-build": "go-build-cache", "yarn": "yarn-cache",
	})
	assertTags(t, matched(t, m, "/gp1/pkg", ls("mod/")), map[string]string{"mod": "go-mod-cache"})
	assertTags(t, matched(t, m, "/opt/cargo", ls("registry/", "bin/")), map[string]string{"registry": "cargo-registry"})
	assertTags(t, matched(t, m, "/npm", ls("_cacache/")), map[string]string{"_cacache": "npm-cache"})

	// On macOS, specific caches in ~/Library/Caches win over the generic
	// rule, which tags each app's cache rather than the folder itself.
	mac := compile(t, "darwin")
	caches := p("darwin", "Library", "Caches")
	got := matched(t, mac, caches, ls("pip/", "go-build/", "Yarn/", "com.apple.Safari/", "notes.db"))
	assertTags(t, got, map[string]string{
		"pip": "pip-cache", "go-build": "go-build-cache", "Yarn": "yarn-cache",
		"com.apple.Safari": "macos-caches", "notes.db": "macos-caches",
	})
	assertTags(t, matched(t, mac, p("darwin", "Library"), ls("Caches/")), map[string]string{})
	assertTags(t, matched(t, mac, p("darwin", ".cache"), ls("uv/")), map[string]string{"uv": "uv-cache"})
	if mac.MatchPath(caches) != 0 || mac.id(mac.MatchPath(caches+"/com.foo")) != "macos-caches" {
		t.Fatal("MatchPath on ~/Library/Caches")
	}
	got = matched(t, mac, p("darwin", "Library", "Developer", "Xcode"), ls("iOS DeviceSupport/", "DerivedData/", "Archives/"))
	assertTags(t, got, map[string]string{"iOS DeviceSupport": "xcode-device-support", "DerivedData": "xcode-derived-data"})
}

func TestCommands(t *testing.T) {
	m := compileEnv(t, "windows", map[string]string{"SystemDrive": "D:", "SystemRoot": `D:\Windows`})
	if c := rule(t, m, "windows-update-cache").Command; c != "cleanmgr /d D:" {
		t.Fatalf("windows-update-cache command = %q", c)
	}
	if c := rule(t, compile(t, "windows"), "windows-old").Command; c != "cleanmgr /d C:" {
		t.Fatalf("windows-old command = %q", c)
	}
	if r := rule(t, m, "windows-update-cache"); !strings.Contains(r.Description, "wuauserv") || !r.ContentsOnly {
		t.Fatalf("windows-update-cache = %+v", r)
	}
	if c := rule(t, m, "docker-disk").Command; strings.Contains(c, "-a") || strings.Contains(c, "volumes") {
		t.Fatalf("docker command %q removes more than unused data", c)
	}
	if d := rule(t, m, "cargo-registry").Description; !strings.Contains(d, "cargo install cargo-cache") {
		t.Fatalf("cargo-registry description does not say how to get cargo-cache: %q", d)
	}
}

// TestAdvice checks rule data that decides what DiskVis offers to do.
func TestAdvice(t *testing.T) {
	win := compile(t, "windows")
	// Virtual disks, Docker's data, Windows.old and the Recycle Bin are
	// cleaned up with their command or steps, never moved to the trash.
	for _, id := range []string{"docker-disk", "wsl-disk", "vm-disk", "windows-old", "recycle-bin", "ollama-models"} {
		if !rule(t, win, id).NoTrash {
			t.Errorf("%s offers the Recycle Bin", id)
		}
	}
	for _, id := range []string{"node-modules", "os-temp", "npm-cache", "crash-dumps"} {
		if rule(t, win, id).NoTrash {
			t.Errorf("%s does not offer the Recycle Bin", id)
		}
	}
	// A dist folder that Git may track is only a "review" match.
	if r := rule(t, win, "dist-output"); r.Safety != Review {
		t.Errorf("dist-output safety = %s", r.Safety)
	}
	// Only the old part of Temp is emptied.
	if r := rule(t, win, "os-temp"); r.OlderThanDays != 7 || !r.ContentsOnly || r.Safety != Safe {
		t.Errorf("os-temp = %+v", r)
	}
	// The Recycle Bin command empties the drives of the matches only, and
	// asks first (no -Force).
	bin := rule(t, win, "recycle-bin")
	if c := bin.CommandFor([]string{`D:\$Recycle.Bin`, `c:\$Recycle.Bin`, `D:\x`}); c != "Clear-RecycleBin -DriveLetter C, D" {
		t.Errorf("recycle-bin command = %q", c)
	}
	if c := bin.CommandFor([]string{`\\server\share\$Recycle.Bin`}); c != "" {
		t.Errorf("recycle-bin command without a drive = %q", c)
	}
	if c := rule(t, win, "npm-cache"); c.CommandFor(nil) != c.Command {
		t.Errorf("CommandFor changed %q", c.Command)
	}
	// Commands must run as they are in PowerShell and cmd: no "<name>"
	// placeholders (a redirect there), no "&&" or ";" chains.
	for _, goos := range []string{"windows", "linux", "darwin"} {
		for _, r := range compile(t, goos).Rules() {
			if strings.ContainsAny(r.Command, "<>;") || strings.Contains(r.Command, "&&") {
				t.Errorf("%s: %s command %q does not run as it is", goos, r.ID, r.Command)
			}
		}
	}
	// wsl --manage --compact is not in Microsoft's documentation; the
	// rule stops WSL and its description gives the documented steps.
	if c := rule(t, win, "wsl-disk").Command; c != "wsl --shutdown" {
		t.Errorf("wsl-disk command = %q", c)
	}
	// Yarn 2+ loads packages from its global cache: rebuildable, not safe.
	linux := compile(t, "linux")
	assertTags(t, matched(t, linux, p("linux", ".yarn", "berry"), ls("cache/")), map[string]string{"cache": "yarn-berry-cache"})
	assertTags(t, matched(t, win, p("windows", "AppData", "Local", "Yarn"), ls("Cache/")), map[string]string{"Cache": "yarn-cache"})
	assertTags(t, matched(t, win, p("windows", "AppData", "Local", "Yarn", "Berry"), ls("cache/")), map[string]string{"cache": "yarn-berry-cache"})
	if r := rule(t, linux, "yarn-berry-cache"); r.Safety != Rebuildable {
		t.Errorf("yarn-berry-cache safety = %s", r.Safety)
	}
	// olderThanDays only makes sense for folders that are emptied.
	if _, err := Compile([]byte(`[{"id":"x","name":"x","description":"x","safety":"safe","olderThanDays":3}]`), Env{GOOS: "linux"}); err == nil {
		t.Error("olderThanDays without contentsOnly accepted")
	}
}

func TestInSoftware(t *testing.T) {
	m := compile(t, "windows")
	for dir, want := range map[string]bool{
		p("windows", "AppData", "Local", "Programs", "WebStorm", "jbr"):                    true,
		p("windows", "AppData", "Roaming", "JetBrains", "PyCharm2026.3", "plugins", "x"):   true,
		p("windows", ".cargo", "bin"):                                                      true,
		p("windows", ".rustup", "toolchains", "stable", "lib", "rustlib"):                  true,
		p("windows", "AppData", "Local", "Python", "pythoncore-3.15-64", "Doc"):            true,
		p("windows", ".lmstudio", "extensions", "backends", "llama.cpp-win-x86_64-2.39.0"): true,
		p("windows", "AppData", "Local", "Temp", "unpacked"):                               false,
		p("windows", "projects", "DiskVis", "frontend"):                                    false,
		p("windows", "Documents", "Backup"):                                                false,
	} {
		if got := m.InSoftware(dir); got != want {
			t.Errorf("InSoftware(%s) = %v, want %v", dir, got, want)
		}
	}
}

func TestAliases(t *testing.T) {
	// LOCALAPPDATA in 8.3 form must not stop the rules from matching the
	// long paths a scan sees.
	env := Env{
		GOOS: "windows", Home: `C:\Users\ALICE~1`,
		Getenv: func(v string) string {
			if v == "LOCALAPPDATA" {
				return `C:\Users\ALICE~1\AppData\Local`
			}
			return ""
		},
		Aliases: func(p string) []string {
			return []string{strings.Replace(p, `ALICE~1`, "alice", 1)}
		},
	}
	m, err := Compile(rulesJSON, env)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{`C:\Users\alice\AppData\Local`, `C:\Users\ALICE~1\AppData\Local`} {
		assertTags(t, matched(t, m, dir, ls("Temp/")), map[string]string{"Temp": "os-temp"})
	}
	// Project exclusions follow the aliases too.
	got := matched(t, m, `C:\Users\alice\AppData\Local\Discord\app`, ls("package.json", ".git/", "node_modules/"))
	assertTags(t, got, map[string]string{})
}

func TestResolveExisting(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o750); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	got := resolveExisting(filepath.Join(link, "missing", "cache"), filepath.EvalSymlinks)
	if want := filepath.Join(target, "missing", "cache"); got != want {
		t.Fatalf("resolveExisting = %q, want %q", got, want)
	}
	if a := hostAliases(filepath.Join(link, "x")); len(a) == 0 || a[0] != filepath.Join(target, "x") {
		t.Fatalf("hostAliases = %v", a)
	}
}

func TestOSPath(t *testing.T) {
	win, unix := osPath{windows: true}, osPath{}
	for in, want := range map[string]string{
		`C:/Users//me/./x/`: `C:\Users\me\x`, `c:\`: `c:\`, `\\srv\share\a\..\b`: `\\srv\share\b`, `C:`: "", `rel\x`: "", `\x`: "",
	} {
		got, abs := win.clean(in)
		if (want == "") == abs || (abs && got != want) {
			t.Errorf("windows clean(%q) = %q, %v; want %q", in, got, abs, want)
		}
	}
	for _, c := range []struct {
		o                  osPath
		in, parent, name   string
		ok                 bool
		base, parentOfBase string
	}{
		{win, `C:\Users\me`, `C:\Users`, "me", true, "me", `C:\Users`},
		{win, `C:\Users`, `C:\`, "Users", true, "Users", `C:\`},
		{win, `C:\`, "", "", false, `C:\`, ""},
		{win, `\\srv\share\x`, `\\srv\share\`, "x", true, "x", `\\srv\share`},
		{unix, "/home/me", "/home", "me", true, "me", "/home"},
		{unix, "/tmp", "/", "tmp", true, "tmp", "/"},
		{unix, "/", "", "", false, "/", ""},
	} {
		parent, name, ok := c.o.split(c.in)
		if parent != c.parent || name != c.name || ok != c.ok {
			t.Errorf("split(%q) = %q, %q, %v", c.in, parent, name, ok)
		}
		if got := c.o.base(c.in); got != c.base && c.ok {
			t.Errorf("base(%q) = %q", c.in, got)
		}
		if got := c.o.parent(c.in); got != c.parentOfBase {
			t.Errorf("parent(%q) = %q, want %q", c.in, got, c.parentOfBase)
		}
	}
}

func TestFiles(t *testing.T) {
	m := compile(t, "windows")
	l := ls("win11.iso", "small.log", "big.log", "setup.exe", "ext4.vhdx", "readme.md")
	l[2].size = 200 << 20
	assertTags(t, matched(t, m, `D:\data`, l), map[string]string{
		"win11.iso": "disk-images", "big.log": "large-logs", "ext4.vhdx": "wsl-disk",
	})

	// Installers only count directly in a Downloads folder; a DMG there is
	// an installer, elsewhere a disk image.
	got := matched(t, m, p("windows", "Downloads"), ls("setup.exe", "App.dmg", "photo.jpg"))
	assertTags(t, got, map[string]string{"setup.exe": "old-installers", "App.dmg": "old-installers"})
}

func TestArchiveHeuristic(t *testing.T) {
	m := compile(t, "linux")
	got := matched(t, m, "/data", ls("bvh.zip", "bvh/", "src.tar.gz", "src/", "lonely.7z", "notes.zip", "notes"))
	assertTags(t, got, map[string]string{"bvh.zip": "extracted-archive", "src.tar.gz": "extracted-archive"})
}

func TestCaseFolding(t *testing.T) {
	win := compile(t, "windows")
	got := matched(t, win, `D:\src\app`, ls("Node_Modules/", "PACKAGE.JSON", "Yarn.Lock", "Win11.ISO", "BVH.zip", "bvh/"))
	assertTags(t, got, map[string]string{"Node_Modules": "node-modules", "Win11.ISO": "disk-images", "BVH.zip": "extracted-archive"})
	assertTags(t, matched(t, win, `C:\USERS\ME\APPDATA\LOCAL`, ls("TEMP/")), map[string]string{"TEMP": "os-temp"})

	// Linux file systems are case-sensitive, and so is matching there.
	lin := compile(t, "linux")
	assertTags(t, matched(t, lin, "/src/app", ls("Node_Modules/", "package.json", "yarn.lock")), map[string]string{})
}

func TestCompileErrors(t *testing.T) {
	bad := []string{
		`[{"id":"x","name":"x","description":"x","safety":"maybe"}]`,
		`[{"id":"x","name":"x","description":"x","safety":"safe","match":{"files":["a*b"]}}]`,
		`[{"id":"x","name":"x","description":"x","safety":"safe","match":{"dirs":["a"],"evidence":["m"],"inside":["i"]}}]`,
		`[{"id":"x","name":"x","description":"x","safety":"safe","match":{"dirs":["a"],"gitignored":true,"inside":["i"]}}]`,
		`[{"id":"x","name":"x","description":"x","safety":"safe","match":{"childrenOf":{"plan9":["/x"]}}}]`,
		`[{"id":"x","name":"x","description":"x","safety":"safe","match":{"heuristic":"magic"}}]`,
		`[{"id":"x","name":"x","description":"x","safety":"safe"},{"id":"x","name":"x","description":"x","safety":"safe"}]`,
	}
	for _, b := range bad {
		if _, err := Compile([]byte(b), HostEnv()); err == nil {
			t.Errorf("Compile(%s) succeeded", b)
		}
	}
}

func BenchmarkMatch(b *testing.B) {
	m := compile(b, runtime.GOOS)
	var l Listing = ls("README.md", "main.go", "go.mod", "internal/", "cmd/", "frontend/", "Taskfile.yml", "image.png", "notes.txt", "data.bin")
	dir := p(runtime.GOOS, "src", "project")
	b.ReportAllocs()
	for b.Loop() {
		m.Match(dir, l)
	}
}
