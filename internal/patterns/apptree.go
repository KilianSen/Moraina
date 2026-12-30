package patterns

// appTree recognizes directories that belong to installed software, package
// stores or IDE plugins. They are full of things that look like projects
// (package.json beside build, dist or node_modules; venvs; target folders)
// but are runtime files: deleting them breaks the application, and
// "rebuilding" them is not something the user can do. Project rules never
// match below them.
type appTree struct {
	// names are folded directory names that mark software anywhere below
	// them, on every drive.
	names map[string]bool
	// prefixes are folded directories (system and per-user application and
	// package locations) whose whole subtree is software; allow lists the
	// exceptions below them, such as the temp folder inside AppData.
	prefixes []string
	allow    []string
	// bundles makes "*.app" directories software (macOS application bundles).
	bundles bool
}

// appNames are directory names that hold installed or vendored code.
var appNames = []string{
	"node_modules", "bower_components", "jspm_packages", "app.asar.unpacked",
	"site-packages", "dist-packages", "vendor",
	"Program Files", "Program Files (x86)", "WindowsApps",
	".vscode", ".vscode-insiders", ".vscode-oss", ".vscode-server", ".vscode-server-insiders",
	".cursor", ".cursor-server", ".windsurf", ".windsurf-server", ".positron",
	"JetBrains", ".nvm", ".pyenv", ".rbenv", ".rustup", ".cargo", ".m2", ".gradle",
	".conda", "miniconda3", "anaconda3", "miniforge3", ".bun", ".deno",
	// Homes of tools that install plugins, extensions or runtimes there.
	".lmstudio", ".ollama", ".continue", ".codeium", ".kiro", ".trae", ".zed", ".antigravity",
	".dotnet", ".android", ".pub-cache", ".sdkman", ".volta", ".fnm", ".rye", ".pixi",
	".julia", ".juliaup", ".ghcup", ".stack", ".elan", ".opam", ".platformio", ".arduino15",
	".espressif", ".nimble",
}

// appPrefixes are the software locations per OS key; "~" and ${VAR} expand
// as in rule paths.
var appPrefixes = map[string][]string{
	"windows": {
		"${ProgramFiles}", "${ProgramFiles(x86)}", "${ProgramW6432}", "${ProgramData}", "${SystemRoot}",
		"${APPDATA}", "${LOCALAPPDATA}", "~/AppData", "~/scoop", "${ChocolateyInstall}",
	},
	"darwin": {
		"/Applications", "/Library", "/System", "/usr", "/opt", "/nix",
		"~/Applications", "~/Library",
	},
	"linux": {
		"/usr", "/opt", "/snap", "/nix", "/var/lib", "/lib", "/lib64", "/bin", "/sbin", "/etc",
		"~/.config", "~/.var/app", "~/snap", "${XDG_DATA_HOME}", "${XDG_CONFIG_HOME}",
	},
	"unix": {"~/.local", "${XDG_CACHE_HOME}"},
	"all":  {"~/.cache", "~/.npm", "~/.nuget", "~/go/pkg/mod", "${GOMODCACHE}", "${GOPATH}/pkg/mod", "${CARGO_HOME}"},
}

// appAllow are temp folders below software locations (AppData\Local\Temp,
// where downloads and test projects get unpacked).
var appAllow = map[string][]string{
	"windows": {"${LOCALAPPDATA}/Temp", "${TEMP}", "${TMP}"},
}

func (m *Matcher) newAppTree(env Env) appTree {
	a := appTree{names: map[string]bool{}, bundles: env.GOOS == "darwin"}
	for _, n := range appNames {
		a.names[m.key(n)] = true
	}
	collect := func(byOS map[string][]string) []string {
		var out []string
		for key, list := range byOS {
			if key != "all" && !forOS([]string{key}, env.GOOS) {
				continue
			}
			for _, p := range list {
				for _, abs := range m.expand(p, env) {
					out = append(out, m.key(abs))
				}
			}
		}
		return out
	}
	a.prefixes, a.allow = collect(appPrefixes), collect(appAllow)
	return a
}

// InSoftware reports whether the absolute path p lies inside installed
// software, package stores or IDE plugins, where copies and version folders
// side by side are how the software is meant to be (see appTree).
func (m *Matcher) InSoftware(p string) bool {
	var buf [512]byte
	return m.inApp(m.foldTo(buf[:0], m.canonical(p)))
}

// inApp reports whether dir (a folded absolute path) lies inside software.
// Named components win over the temp-folder exceptions, so a node_modules
// unpacked into Temp still counts.
func (m *Matcher) inApp(dir []byte) bool {
	start := 0
	for i := 0; i <= len(dir); i++ {
		if i < len(dir) && !m.os.isSep(dir[i]) {
			continue
		}
		if c := dir[start:i]; len(c) > 0 {
			if m.app.names[string(c)] {
				return true
			}
			if m.app.bundles && len(c) > 4 && string(c[len(c)-4:]) == ".app" {
				return true
			}
		}
		start = i + 1
	}
	for _, p := range m.app.allow {
		if m.os.under(dir, p) {
			return false
		}
	}
	for _, p := range m.app.prefixes {
		if m.os.under(dir, p) {
			return true
		}
	}
	return false
}
