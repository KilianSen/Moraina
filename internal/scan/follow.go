package scan

import (
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// fileID identifies a directory across spellings of its path: the device
// (volume serial number on Windows) and the inode (file index).
type fileID struct{ dev, ino uint64 }

// follower decides which links to folders a scan with FollowLinks descends
// into. Following never counts anything twice and never loops:
//
//   - a target inside the scanned folder is counted where it is anyway;
//   - a target that contains the link would be a loop;
//   - a target already followed (by any spelling of its path, compared by
//     file ID) or inside one already followed is counted there;
//   - a target that holds one already followed is followed, but the one
//     already followed is not read again inside it: it shows there as a
//     folder that is not descended into (like a mount point);
//   - a target on another drive is followed only when crossing drives is on;
//   - a target that is excluded is not followed;
//   - nor is one the scan would not descend into where it is: a kernel
//     filesystem such as /proc or a bind mount (or a folder inside one),
//     or a cloud folder whose listing is not on this disk (unless
//     ReadCloud).
type follower struct {
	once    sync.Once
	root    string // the scanned folder with links resolved
	rootID  fileID
	rootErr error

	mu       sync.Mutex
	ids      map[fileID]bool
	followed []string // targets followed, links resolved
	// nodes holds the target each followed link claimed, so that it is
	// released when the link leaves the tree (release).
	nodes map[*Node]claim
	// inner holds the targets followed that lie inside a target followed
	// later (folded like within does): the scan of that one stops there.
	inner  map[string]bool
	ninner atomic.Int32
}

// claim is the target a followed link holds.
type claim struct {
	id     fileID
	target string
}

// counted reports whether the folder at path, met while reading a target
// that was followed, was already followed itself and counted there.
func (f *follower) counted(path string) bool {
	if f.ninner.Load() == 0 {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inner[foldPath(path)]
}

// follow returns the resolved path and the device of the target of the
// link n in the directory it, if the scan descends into it, and claims
// the target for n. It is called only for links, which are rare, so it may
// make system calls.
func (s *Scan) follow(it item, n *Node) (target string, dev uint64, ok bool) {
	f := s.resolveFollow(it, n.Name)
	if !s.claim(n, f) {
		return "", 0, false
	}
	return f.target, f.dev, true
}

// resolveFollow finds out where the link name in the directory it leads
// and whether the scan may descend there, as far as that does not depend
// on the targets already followed: claim decides the rest. It makes the
// system calls following needs, and registers nothing.
func (s *Scan) resolveFollow(it item, name string) followed {
	f := &s.follower
	f.once.Do(func() {
		f.root, f.rootID, f.rootErr = resolveDir(s.Tree.RootPath)
	})
	if f.rootErr != nil {
		return followed{}
	}
	target, id, err := resolveDir(filepath.Join(it.path, name))
	if err != nil {
		return followed{}
	}
	if s.opts.OneFileSystem && id.dev != f.rootID.dev && (s.dataDev == 0 || id.dev != s.dataDev) {
		return followed{}
	}
	here, _, err := resolveDir(it.path)
	if err != nil {
		return followed{}
	}
	if s.opts.Exclude.covers(target) || within(f.root, target) || within(target, here) || s.offLimits(target) {
		return followed{}
	}
	dev := id.dev
	if runtime.GOOS == "windows" {
		dev = 0 // items carry devOf's device, always 0 on Windows
	}
	return followed{target: target, id: id, dev: dev, ok: true}
}

// claim registers the target fl, found out by resolveFollow, for the link
// n, unless it is followed already (by any spelling of its path) or lies
// inside a target followed. It makes no system calls: a live refresh
// calls it with the tree locked for writing.
func (s *Scan) claim(n *Node, fl followed) bool {
	if !fl.ok {
		return false
	}
	f := &s.follower
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ids[fl.id] {
		return false
	}
	for _, done := range f.followed {
		if within(done, fl.target) {
			return false
		}
	}
	if f.ids == nil {
		f.ids = map[fileID]bool{}
		f.nodes = map[*Node]claim{}
	}
	f.ids[fl.id] = true
	f.followed = append(f.followed, fl.target)
	f.nodes[n] = claim{fl.id, fl.target}
	f.setInner()
	return true
}

// release gives up the target the followed link n claimed, when n leaves
// the tree (removed, or replaced by a refresh): another link may follow it
// then, or a folder inside or around it. A link that claimed nothing is
// ignored. It makes no system calls.
func (s *Scan) release(n *Node) {
	f := &s.follower
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.nodes[n]
	if !ok {
		return
	}
	delete(f.nodes, n)
	delete(f.ids, c.id)
	if i := slices.Index(f.followed, c.target); i >= 0 {
		f.followed = slices.Delete(f.followed, i, i+1)
	}
	f.setInner()
}

// setInner works out inner from the targets followed. Caller holds f.mu.
func (f *follower) setInner() {
	clear(f.inner)
	for _, outer := range f.followed {
		for _, done := range f.followed {
			if done != outer && within(outer, done) {
				if f.inner == nil {
					f.inner = map[string]bool{}
				}
				f.inner[foldPath(done)] = true
			}
		}
	}
	f.ninner.Store(int32(len(f.inner)))
}

// offLimits reports whether the scan stops at the folder target, met as a
// link's target: in a kernel filesystem or bind mount, or a cloud folder.
func (s *Scan) offLimits(target string) bool {
	for p := target; ; {
		if s.pseudo[p] || s.binds[p] {
			return true
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	return !s.opts.ReadCloud && cloudDir(target)
}

var errNotDir = errors.New("not a directory")

// within is inside, ignoring case on Windows and macOS.
func within(root, path string) bool {
	return inside(foldPath(root), foldPath(path))
}

// foldPath folds the case of path on Windows and macOS, whose file names
// ignore it.
func foldPath(path string) string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(path)
	}
	return path
}
