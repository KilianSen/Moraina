package patterns

import (
	"path"
	"strings"
)

// osPath does path arithmetic for a target GOOS instead of the host's, so
// that the rules of every OS compile (and are tested) the same anywhere.
type osPath struct{ windows bool }

func (o osPath) sep() byte {
	if o.windows {
		return '\\'
	}
	return '/'
}

func (o osPath) isSep(c byte) bool { return c == '/' || (o.windows && c == '\\') }

// clean returns p cleaned and spelled with the target's separator, and
// whether it is absolute there. Relative paths are returned unchanged.
func (o osPath) clean(p string) (string, bool) {
	if !o.windows {
		if !strings.HasPrefix(p, "/") {
			return p, false
		}
		return path.Clean(p), true
	}
	s := strings.ReplaceAll(p, `\`, "/")
	vol := volumeLen(s)
	if vol == 0 || !strings.HasPrefix(s[vol:], "/") {
		return p, false // relative, or drive-relative like C:foo
	}
	return strings.ReplaceAll(s[:vol]+path.Clean(s[vol:]), "/", `\`), true
}

// volumeLen returns the length of the Windows volume name of the
// slash-separated path s: "C:" or "//server/share"; 0 if it has none.
func volumeLen(s string) int {
	if len(s) >= 2 && s[1] == ':' && ('a' <= s[0]|0x20 && s[0]|0x20 <= 'z') {
		return 2
	}
	if !strings.HasPrefix(s, "//") || len(s) < 3 || s[2] == '/' {
		return 0
	}
	server := strings.IndexByte(s[2:], '/')
	if server < 0 {
		return 0
	}
	share := 2 + server + 1
	if share >= len(s) || s[share] == '/' {
		return 0
	}
	if end := strings.IndexByte(s[share:], '/'); end >= 0 {
		return share + end
	}
	return len(s)
}

// split splits the clean absolute path p into its parent directory (with a
// trailing separator only for a root) and its last element; ok is false for
// a root.
func (o osPath) split(p string) (parent, name string, ok bool) {
	i := strings.LastIndexByte(p, o.sep())
	if i < 0 || i == len(p)-1 {
		return "", "", false
	}
	name = p[i+1:]
	root := 0
	if o.windows {
		root = volumeLen(strings.ReplaceAll(p, `\`, "/"))
		if i < root {
			return "", "", false
		}
	}
	if i == root {
		return p[:i+1], name, true
	}
	return p[:i], name, true
}

// join appends name to the directory dir.
func (o osPath) join(dir, name string) string {
	if dir != "" && o.isSep(dir[len(dir)-1]) {
		return dir + name
	}
	return dir + string(o.sep()) + name
}

// base returns the last element of dir, ignoring trailing separators,
// without allocating.
func (o osPath) base(dir string) string {
	end := len(dir)
	for end > 1 && o.isSep(dir[end-1]) {
		end--
	}
	start := end
	for start > 0 && !o.isSep(dir[start-1]) {
		start--
	}
	return dir[start:end]
}

// parent returns the directory containing dir, as base sees it.
func (o osPath) parent(dir string) string {
	end := len(dir)
	for end > 1 && o.isSep(dir[end-1]) {
		end--
	}
	i := end
	for i > 0 && !o.isSep(dir[i-1]) {
		i--
	}
	if i == 0 || i == end {
		return "" // no parent, or dir is a root
	}
	p := dir[:i] // ends with a separator
	j := len(p)
	for j > 1 && o.isSep(p[j-1]) {
		j--
	}
	if o.windows && j == 2 && p[1] == ':' {
		return p[:3] // the drive root keeps its separator
	}
	return p[:j]
}

// under reports whether the folded path d is prefix or lies below it.
func (o osPath) under(d []byte, prefix string) bool {
	if prefix == "" || len(d) < len(prefix) || string(d[:len(prefix)]) != prefix {
		return false
	}
	return len(d) == len(prefix) || o.isSep(d[len(prefix)]) || o.isSep(prefix[len(prefix)-1])
}
