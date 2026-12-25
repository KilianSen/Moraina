package patterns

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"

	"moraina/internal/fsutil"
)

// HostEnv is the environment of the running process. Under sudo, "~" is
// the invoking user's home rather than /root, since that is where their
// caches and projects are.
func HostEnv() Env {
	home, _ := os.UserHomeDir()
	if h := sudoHome(); h != "" {
		home = h
	}
	return Env{GOOS: runtime.GOOS, Home: home, Getenv: os.Getenv, Aliases: hostAliases, DriveAlias: fsutil.DriveAlias}
}

// sudoHome returns the home of the user who ran sudo, or "".
func sudoHome() string {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		return ""
	}
	name := os.Getenv("SUDO_USER")
	if name == "" || name == "root" {
		return ""
	}
	u, err := user.Lookup(name)
	if err != nil {
		return ""
	}
	return u.HomeDir
}

// hostAliases returns the other spellings of the absolute path p a scan may
// meet: with symlinks (and macOS's /var -> /private/var) resolved, and on
// Windows with 8.3 short names such as ALICE~1 expanded.
func hostAliases(p string) []string {
	var out []string
	for _, f := range []func(string) (string, error){filepath.EvalSymlinks, longPath} {
		if a := resolveExisting(p, f); a != "" && a != p && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// resolveExisting applies f to the longest existing prefix of p and appends
// the rest, so that paths that do not exist yet still get resolved parents.
// It returns "" if f fails for every prefix.
func resolveExisting(p string, f func(string) (string, error)) string {
	rest := ""
	for q := p; ; {
		if r, err := f(q); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(q)
		if parent == q {
			return ""
		}
		rest = filepath.Join(filepath.Base(q), rest)
		q = parent
	}
}
