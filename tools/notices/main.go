// Command notices writes THIRD-PARTY-NOTICES.md: the license texts of the
// Go modules linked into the release binaries (the GUI for Windows, macOS
// and Linux, moraina-cli for all six targets) and of the npm packages in
// the frontend bundle (frontend/package.json's dependencies and theirs).
//
// Run it from the repository root after `npm ci` in frontend/:
//
//	go run ./tools/notices            # writes THIRD-PARTY-NOTICES.md
//	go run ./tools/notices -check     # fails if the file is out of date
//
// The Go modules come from `go list -deps` for each release configuration,
// their license files from the module cache; the npm packages from
// frontend/node_modules, resolved the way Node resolves them.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// target is one build of a release binary: what release.yml builds.
type target struct {
	goos, goarch, cgo, tags, pkg string
}

var targets = []target{
	{"windows", "amd64", "0", "production", "."},
	{"linux", "amd64", "1", "production", "."},
	{"darwin", "amd64", "1", "production", "."},
	{"darwin", "arm64", "1", "production", "."},
	{"windows", "amd64", "0", "", "./cmd/moraina-cli"},
	{"windows", "arm64", "0", "", "./cmd/moraina-cli"},
	{"linux", "amd64", "0", "", "./cmd/moraina-cli"},
	{"linux", "arm64", "0", "", "./cmd/moraina-cli"},
	{"darwin", "amd64", "0", "", "./cmd/moraina-cli"},
	{"darwin", "arm64", "0", "", "./cmd/moraina-cli"},
	{"windows", "amd64", "0", "", "./cmd/moraina-launcher"},
}

// component is one third-party module or package and its license files.
type component struct {
	name, version, license string
	files                  []licenseFile
}

func (c component) title() string {
	return strings.TrimSpace(c.name + " " + c.version)
}

type licenseFile struct {
	name, text string
}

func main() {
	out := flag.String("o", "THIRD-PARTY-NOTICES.md", "output file")
	check := flag.Bool("check", false, "fail if the output file is out of date instead of writing it")
	frontend := flag.String("frontend", "frontend", "the frontend folder (with node_modules installed)")
	flag.Parse()

	if err := run(*out, *frontend, *check); err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

func run(out, frontend string, check bool) error {
	goDeps, err := goComponents()
	if err != nil {
		return err
	}
	npmDeps, err := npmComponents(frontend)
	if err != nil {
		return err
	}
	var missing []string
	for _, c := range slices.Concat(goDeps, npmDeps) {
		if len(c.files) == 0 && c.license == "" {
			missing = append(missing, c.name+"@"+c.version)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("no license file found for: %s", strings.Join(missing, ", "))
	}
	doc := render(goDeps, npmDeps)
	if check {
		old, err := os.ReadFile(out) //nolint:gosec // the output file named on the command line
		if err != nil {
			return err
		}
		if !bytes.Equal(bytes.ReplaceAll(old, []byte("\r\n"), []byte("\n")), doc) {
			return fmt.Errorf("%s is out of date: run go run ./tools/notices", out)
		}
		return nil
	}
	return os.WriteFile(out, doc, 0o644) //nolint:gosec // a public document in the repository
}

// goComponents lists the third-party modules linked into any release
// binary, plus the Go standard library and runtime.
func goComponents() ([]component, error) {
	versions := map[string]string{}
	for _, t := range targets {
		args := []string{"list", "-e", "-deps", "-f", "{{if .Module}}{{.Module.Path}} {{.Module.Version}}{{end}}"}
		if t.tags != "" {
			args = append(args, "-tags", t.tags)
		}
		args = append(args, t.pkg)
		cmd := exec.CommandContext(context.Background(), "go", args...)
		cmd.Env = append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.goarch, "CGO_ENABLED="+t.cgo)
		cmd.Stderr = os.Stderr
		b, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list for %s/%s %s: %w", t.goos, t.goarch, t.pkg, err)
		}
		for line := range strings.Lines(string(b)) {
			path, version, ok := strings.Cut(strings.TrimSpace(line), " ")
			if ok && version != "" { // the main module has no version
				versions[path] = version
			}
		}
	}

	comps := make([]component, 0, len(versions)+1)
	goroot, err := goEnv("GOROOT")
	if err != nil {
		return nil, err
	}
	// No version: it would change with the toolchain that runs this.
	std := component{name: "Go standard library and runtime"}
	std.files = licenseFiles(goroot)
	comps = append(comps, std)

	paths := make([]string, 0, len(versions))
	for p := range versions {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		dir, err := moduleDir(p, versions[p])
		if err != nil {
			return nil, err
		}
		comps = append(comps, component{name: p, version: versions[p], files: licenseFiles(dir)})
	}
	return comps, nil
}

func goEnv(name string) (string, error) {
	b, err := exec.CommandContext(context.Background(), "go", "env", name).Output() //nolint:gosec // a fixed go env variable name
	if err != nil {
		return "", fmt.Errorf("go env %s: %w", name, err)
	}
	return strings.TrimSpace(string(b)), nil
}

func moduleDir(path, version string) (string, error) {
	//nolint:gosec // module paths and versions from go list
	cmd := exec.CommandContext(context.Background(), "go", "mod", "download", "-json", path+"@"+version)
	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go mod download %s@%s: %w", path, version, err)
	}
	var m struct{ Dir string }
	if err := json.Unmarshal(b, &m); err != nil {
		return "", fmt.Errorf("go mod download %s@%s: %w", path, version, err)
	}
	return m.Dir, nil
}

// licenseFiles returns the license and notice files at the top of dir.
func licenseFiles(dir string) []licenseFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []licenseFile
	for _, e := range entries {
		if e.IsDir() || !isLicenseName(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // license files in the module cache and node_modules
		if err != nil {
			continue
		}
		text := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
		files = append(files, licenseFile{name: e.Name(), text: text})
	}
	slices.SortFunc(files, func(a, b licenseFile) int { return strings.Compare(a.name, b.name) })
	return files
}

func isLicenseName(name string) bool {
	base := strings.ToUpper(strings.TrimSuffix(name, filepath.Ext(name)))
	switch filepath.Ext(strings.ToLower(name)) {
	case "", ".md", ".txt", ".markdown":
	default:
		return false
	}
	for _, prefix := range []string{"LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS"} {
		if base == prefix || strings.HasPrefix(base, prefix+"-") || strings.HasPrefix(base, prefix+"_") {
			return true
		}
	}
	return false
}

type packageJSON struct {
	Name                 string            `json:"name"`
	Version              string            `json:"version"`
	License              json.RawMessage   `json:"license"`
	Dependencies         map[string]string `json:"dependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
}

func readPackage(dir string) (packageJSON, error) {
	var p packageJSON
	b, err := os.ReadFile(filepath.Join(dir, "package.json")) //nolint:gosec // package.json files in node_modules
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(b, &p)
	return p, err
}

// npmComponents walks the production dependencies of the frontend from its
// package.json through node_modules.
func npmComponents(frontend string) ([]component, error) {
	root, err := filepath.Abs(frontend)
	if err != nil {
		return nil, err
	}
	top, err := readPackage(root)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(root, "node_modules")); err != nil {
		return nil, fmt.Errorf("run npm ci in %s first: %w", frontend, err)
	}

	seen := map[string]component{} // by package folder
	type item struct{ name, from string }
	queue := make([]item, 0, len(top.Dependencies))
	for _, name := range sortedKeys(top.Dependencies) {
		queue = append(queue, item{name, root})
	}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		dir, ok := resolve(it.name, it.from, root)
		if !ok {
			return nil, fmt.Errorf("package %s (needed from %s) is not installed", it.name, it.from)
		}
		if _, done := seen[dir]; done {
			continue
		}
		p, err := readPackage(dir)
		if err != nil {
			return nil, err
		}
		seen[dir] = component{name: p.Name, version: p.Version, license: licenseField(p.License), files: licenseFiles(dir)}
		for _, name := range sortedKeys(p.Dependencies) {
			queue = append(queue, item{name, dir})
		}
		for _, name := range sortedKeys(p.OptionalDependencies) {
			if _, ok := resolve(name, dir, root); ok { // only those installed here
				queue = append(queue, item{name, dir})
			}
		}
	}

	comps := make([]component, 0, len(seen))
	for _, c := range seen {
		comps = append(comps, c)
	}
	slices.SortFunc(comps, func(a, b component) int {
		if c := strings.Compare(a.name, b.name); c != 0 {
			return c
		}
		return strings.Compare(a.version, b.version)
	})
	return slices.CompactFunc(comps, func(a, b component) bool {
		return a.name == b.name && a.version == b.version
	}), nil
}

// resolve finds the folder of package name as required from folder from:
// node_modules/name in from and each folder above it, up to root.
func resolve(name, from, root string) (string, bool) {
	for dir := from; ; dir = filepath.Dir(dir) {
		candidate := filepath.Join(dir, "node_modules", filepath.FromSlash(name))
		if st, err := os.Stat(filepath.Join(candidate, "package.json")); err == nil && !st.IsDir() {
			return candidate, true
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", false
		}
		if dir == root || filepath.Dir(dir) == dir {
			return "", false
		}
	}
}

func licenseField(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct{ Type string }
	if json.Unmarshal(raw, &obj) == nil {
		return obj.Type
	}
	return ""
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// noLicenseFileNotes point packages without a license file of their own
// to where the full text is.
var noLicenseFileNotes = map[string]string{
	"@wailsio/runtime": "It is part of Wails; the license text is under github.com/wailsapp/wails/v3 above.",
}

func render(goDeps, npmDeps []component) []byte {
	var b bytes.Buffer
	b.WriteString(`# Third-party notices

Moraina includes the following third-party software. Each is listed with
its license text as shipped by its authors.

This file is generated by ` + "`go run ./tools/notices`" + `; do not edit it by hand.

`)
	section := func(title, intro string, comps []component) {
		fmt.Fprintf(&b, "## %s\n\n%s\n\n", title, intro)
		for _, c := range comps {
			fmt.Fprintf(&b, "- %s\n", c.title())
		}
		b.WriteString("\n")
		for _, c := range comps {
			fmt.Fprintf(&b, "### %s\n\n", c.title())
			if c.license != "" {
				fmt.Fprintf(&b, "License: %s\n\n", c.license)
			}
			if len(c.files) == 0 {
				b.WriteString("The package ships no license file; its package.json names the license above.")
				if note := noLicenseFileNotes[c.name]; note != "" {
					b.WriteString(" " + note)
				}
				b.WriteString("\n\n")
			}
			for _, f := range c.files {
				fence := "```"
				for strings.Contains(f.text, fence) {
					fence += "`"
				}
				fmt.Fprintf(&b, "%s:\n\n%stext\n%s\n%s\n\n", f.name, fence, f.text, fence)
			}
		}
	}
	section("Go modules", "Linked into the Moraina app and moraina-cli.", goDeps)
	section("npm packages", "Bundled into the Moraina app's interface.", npmDeps)
	return append(bytes.TrimRight(b.Bytes(), "\n"), '\n')
}
