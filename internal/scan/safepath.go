package scan

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// ErrUnsafePath is returned by LocalPath for a node whose path would not
// name an item inside the scanned folder on this system.
var ErrUnsafePath = errors.New("its path does not lead to an item in the scanned folder")

// LocalPath returns the absolute path of the node with the given ID for an
// action on the file itself (reveal, open, move to the trash), after
// checking that it names an item inside the scanned folder on this system:
// every name on the way is a single name here (no separator, "." or ".."),
// and the joined path still lies under the root. A tree read from a crafted
// snapshot can hold names that pass as names on another system but would
// lead elsewhere here.
func (t *Tree) LocalPath(id uint32) (string, error) {
	n := t.Get(id)
	if n == nil {
		return "", ErrUnknownNode
	}
	if !filepath.IsAbs(t.RootPath) {
		return "", fmt.Errorf("%w (the root %q is not an absolute path here)", ErrUnsafePath, t.RootPath)
	}
	win := runtime.GOOS == "windows"
	for p := n; p.Parent != nil; p = p.Parent {
		if !validName(p.Name, win) {
			return "", fmt.Errorf("%w (bad name %q)", ErrUnsafePath, p.Name)
		}
	}
	path := t.path(n)
	if !under(path, filepath.Clean(t.RootPath), win) {
		return "", ErrUnsafePath
	}
	return path, nil
}

// under reports whether path is root or lies inside it, ignoring case on
// Windows.
func under(path, root string, foldCase bool) bool {
	path = filepath.Clean(path)
	if len(path) < len(root) {
		return false
	}
	head := path[:len(root)]
	if foldCase && !strings.EqualFold(head, root) || !foldCase && head != root {
		return false
	}
	return len(path) == len(root) || strings.HasSuffix(root, string(filepath.Separator)) ||
		path[len(root)] == filepath.Separator
}

// LongestPath returns the length in bytes of the longest path below the
// node with the given ID, its own included, as the tree knows it: what a
// call that acts on a whole folder must be able to handle (Windows'
// Recycle Bin deletes what is longer than MAX_PATH). 0 if the ID is
// unknown. Bytes are never fewer than the UTF-16 units Windows counts.
func (t *Tree) LongestPath(id uint32) int {
	n := t.Get(id)
	if n == nil {
		return 0
	}
	base := len(t.path(n))
	t.mu.RLock()
	defer t.mu.RUnlock()
	type frame struct {
		n   *Node
		len int
	}
	longest := base
	stack := []frame{{n, base}}
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		longest = max(longest, f.len)
		for _, c := range f.n.children {
			if !c.has(flagRemoved) {
				stack = append(stack, frame{c, f.len + 1 + len(c.Name)})
			}
		}
	}
	return longest
}

// ChildNames returns the names of the children of the node with the given
// ID that were not removed, nil if the ID is unknown.
func (t *Tree) ChildNames(id uint32) []string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	n := t.lookup(id)
	if n == nil {
		return nil
	}
	out := make([]string, 0, len(n.children))
	for _, c := range n.children {
		if !c.has(flagRemoved) {
			out = append(out, c.Name)
		}
	}
	return out
}
