package patterns

import (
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

// root is the file system root of the current drive, so that test paths
// are absolute on every OS.
func root() string {
	wd, err := filepath.Abs(".")
	if err != nil {
		panic(err)
	}
	return filepath.VolumeName(wd) + string(filepath.Separator)
}

func abs(parts ...string) string { return filepath.Join(append([]string{root()}, parts...)...) }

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

func compile(t testing.TB, goos string) *Matcher {
	t.Helper()
	env := Env{GOOS: goos, Home: abs("home", "me"), Getenv: func(v string) string {
		switch v {
		case "LOCALAPPDATA":
			return abs("home", "me", "AppData", "Local")
		case "TMPDIR":
			return abs("tmp", "x")
		}
		return ""
	}}
	m, err := Compile(rulesJSON, env)
	if err != nil {
		t.Fatal(err)
	}
	return m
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
		}
	}
	if Default() == nil {
		t.Fatal("no default matcher")
	}
}

func TestMarkers(t *testing.T) {
	m := compile(t, "linux")
	got := matched(t, m, abs("src", "app"), ls(
		"node_modules/", "package.json", "target/", "build/", "bin/", "obj/", "app.csproj", "__pycache__/", ".next/",
	))
	want := map[string]string{
		"node_modules": "node-modules", "build": "build-output", "bin": "dotnet-build", "obj": "dotnet-build",
		"__pycache__": "python-caches", ".next": "js-framework-cache",
	}
	assertTags(t, got, want)

	// Without a marker, generic names are left alone, and a file named like
	// a matched directory is not a directory.
	got = matched(t, m, abs("src", "lib"), ls("node_modules/", "build/", "bin/", "target", "notes.txt"))
	assertTags(t, got, map[string]string{})

	got = matched(t, m, abs("src", "crate"), ls("target/", "Cargo.toml"))
	assertTags(t, got, map[string]string{"target": "rust-target"})
	got = matched(t, m, abs("src", "java"), ls("target/", "pom.xml"))
	assertTags(t, got, map[string]string{"target": "maven-target"})
}

func TestInside(t *testing.T) {
	m := compile(t, "linux")
	if self, _ := m.Match(abs("src", ".venv"), ls("pyvenv.cfg", "lib/", "bin/")); m.id(self) != "python-venv" {
		t.Fatalf(".venv with pyvenv.cfg: self = %q", m.id(self))
	}
	if self, _ := m.Match(abs("src", ".venv"), ls("lib/")); self != 0 {
		t.Fatalf(".venv without pyvenv.cfg: self = %q", m.id(self))
	}
	if self, _ := m.Match(abs("chrome", "Default", "Cache"), ls("Cache_Data/")); m.id(self) != "browser-cache" {
		t.Fatalf("Chromium cache: self = %q", m.id(self))
	}
}

func TestPaths(t *testing.T) {
	m := compile(t, "windows")
	local := abs("home", "me", "AppData", "Local")
	got := matched(t, m, local, ls("Temp/", "npm-cache/", "go-build/", "Other/"))
	assertTags(t, got, map[string]string{"Temp": "os-temp", "npm-cache": "npm-cache", "go-build": "go-build-cache"})

	got = matched(t, m, abs("home", "me", ".cache"), ls("huggingface/", "torch/", "pip/"))
	assertTags(t, got, map[string]string{"huggingface": "huggingface-cache", "torch": "torch-cache"})

	// The same name elsewhere is not a match.
	assertTags(t, matched(t, m, abs("data"), ls("Temp/", "npm-cache/")), map[string]string{})

	if got := m.id(m.MatchPath(filepath.Join(local, "Temp"))); got != "os-temp" {
		t.Fatalf("MatchPath(Temp) = %q", got)
	}
	if m.MatchPath(root()) != 0 {
		t.Fatal("MatchPath(root) matched")
	}

	// Rules for other systems are not compiled in.
	lin := compile(t, "linux")
	assertTags(t, matched(t, lin, abs("home", "me", ".cache"), ls("pip/", "uv/")), map[string]string{"pip": "pip-cache", "uv": "uv-cache"})
	assertTags(t, matched(t, lin, local, ls("Temp/")), map[string]string{})
	assertTags(t, matched(t, lin, abs("vm"), ls("ext4.vhdx")), map[string]string{"ext4.vhdx": "vm-disk"})
}

func TestFiles(t *testing.T) {
	m := compile(t, "windows")
	l := ls("win11.iso", "crash.dmp", "small.log", "big.log", "setup.exe", "ext4.vhdx", "readme.md")
	l[3].size = 200 << 20
	assertTags(t, matched(t, m, abs("data"), l), map[string]string{
		"win11.iso": "disk-images", "crash.dmp": "crash-dumps", "big.log": "large-logs", "ext4.vhdx": "wsl-disk",
	})

	// Installers only count directly in a Downloads folder; a DMG there is
	// an installer, elsewhere a disk image.
	got := matched(t, m, abs("home", "me", "Downloads"), ls("setup.exe", "App.dmg", "photo.jpg"))
	assertTags(t, got, map[string]string{"setup.exe": "old-installers", "App.dmg": "old-installers"})
}

func TestArchiveHeuristic(t *testing.T) {
	m := compile(t, "linux")
	got := matched(t, m, abs("data"), ls("bvh.zip", "bvh/", "src.tar.gz", "src/", "lonely.7z", "notes.zip", "notes"))
	assertTags(t, got, map[string]string{"bvh.zip": "extracted-archive", "src.tar.gz": "extracted-archive"})
}

func TestCaseFolding(t *testing.T) {
	win := compile(t, "windows")
	got := matched(t, win, abs("src", "app"), ls("Node_Modules/", "PACKAGE.JSON", "Win11.ISO", "BVH.zip", "bvh/"))
	assertTags(t, got, map[string]string{"Node_Modules": "node-modules", "Win11.ISO": "disk-images", "BVH.zip": "extracted-archive"})

	upper := strings.ToUpper(abs("home", "me", "AppData", "Local"))
	if runtime.GOOS == "windows" {
		assertTags(t, matched(t, win, upper, ls("TEMP/")), map[string]string{"TEMP": "os-temp"})
	}

	// Linux file systems are case-sensitive, and so is matching there.
	lin := compile(t, "linux")
	assertTags(t, matched(t, lin, abs("src", "app"), ls("Node_Modules/", "package.json")), map[string]string{})
}

func TestCompileErrors(t *testing.T) {
	bad := []string{
		`[{"id":"x","name":"x","description":"x","safety":"maybe"}]`,
		`[{"id":"x","name":"x","description":"x","safety":"safe","match":{"files":["a*b"]}}]`,
		`[{"id":"x","name":"x","description":"x","safety":"safe","match":{"dirs":["a"],"markers":["m"],"inside":["i"]}}]`,
		`[{"id":"x","name":"x","description":"x","safety":"safe","match":{"heuristic":"magic"}}]`,
		`[{"id":"x","name":"x","description":"x","safety":"safe"},{"id":"x","name":"x","description":"x","safety":"safe"}]`,
	}
	for _, b := range bad {
		if _, err := Compile([]byte(b), HostEnv()); err == nil {
			t.Errorf("Compile(%s) succeeded", b)
		}
	}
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

func BenchmarkMatch(b *testing.B) {
	m := compile(b, runtime.GOOS)
	l := ls("README.md", "main.go", "go.mod", "internal/", "cmd/", "frontend/", "Taskfile.yml", "image.png", "notes.txt", "data.bin")
	dir := abs("home", "me", "src", "project")
	b.ReportAllocs()
	for b.Loop() {
		m.Match(dir, l)
	}
}
