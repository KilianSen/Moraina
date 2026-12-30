package scan

import (
	"errors"
	"runtime"
	"strings"
)

var (
	// ErrScanning is returned by Remove while the scan is running, or after
	// Cancel while a worker is still finishing a directory: workers may still
	// attach children to the node or add to its totals.
	ErrScanning = errors.New("the scan is still running or stopping")
	// ErrUnknownNode is returned for an ID that does not exist or whose node
	// was already removed.
	ErrUnknownNode = errors.New("unknown node")
	// ErrRemoveRoot is returned when asked to remove the scan root.
	ErrRemoveRoot = errors.New("the scan root cannot be removed")
)

// flagListed marks a directory whose listing was added to the tree. A
// directory without it (and not a link or mount point) was never read
// because the scan was cancelled first. It sits just below tagShift, away
// from the flags in tree.go.
const flagListed uint32 = 1 << (tagShift - 1)

// Remove detaches the node with the given ID from the tree, after it was
// deleted or moved to the trash, and subtracts it from its ancestors'
// totals. Its ID (and those of its descendants) is rejected by queries
// afterwards. Only allowed once all workers have returned (Idle): after a
// Cancel, Done is closed at once while a worker may still be adding a
// directory it was reading.
func (s *Scan) Remove(id uint32) error {
	select {
	case <-s.idle:
	default:
		return ErrScanning
	}
	if err := s.Tree.remove(id, func(n *Node) { s.forgotten(n) }); err != nil {
		return err
	}
	s.syncTotals() // Progress reports the totals without it
	return nil
}

// remove detaches the node id; gone is called for it and each node below
// it (see Tree.forget).
func (t *Tree) remove(id uint32, gone func(*Node)) error {
	t.lockW()
	defer t.unlockW()
	n := t.lookup(id)
	switch {
	case n == nil:
		return ErrUnknownNode
	case n.Parent == nil:
		return ErrRemoveRoot
	}

	// Readers may hold the old children slice, so build a new one.
	old := n.Parent.children
	kids := make([]*Node, 0, len(old)-1)
	for _, c := range old {
		if c != n {
			kids = append(kids, c)
		}
	}
	n.Parent.children = kids
	n.setFlag(flagRemoved)
	t.removals.Add(1)
	defer t.forget(n, gone) // after the totals, which do not need the children

	// Undo what the scanner added for n: a file counts as one file, a
	// directory it descended into as one directory plus its subtree. Links,
	// mount points and excluded folders were never counted.
	size, alloc := n.size.Load(), n.alloc.Load()
	var files, dirs int64
	switch {
	case n.has(flagLink), n.has(flagMount), n.has(flagExcluded):
	case n.IsDir():
		files, dirs = n.files.Load(), n.dirs.Load()+1
	default:
		files = 1
	}
	for p := n.Parent; p != nil; p = p.Parent {
		p.size.Add(-size)
		p.alloc.Add(-alloc)
		p.files.Add(-files)
		p.dirs.Add(-dirs)
	}
	return nil
}

// addUp marks dir as listed and adds the totals of its listing to it and
// its ancestors. It holds t.mu, so it is ordered against remove: if dir or
// an ancestor was removed first, nothing is added (remove already
// subtracted that subtree's totals, so adding now would leave the
// ancestors too large). Remove waits for Idle, so this should not happen;
// the check is a second line of defence.
func (t *Tree) addUp(dir *Node, size, alloc, files, dirs int64) {
	t.lockW()
	defer t.unlockW()
	dir.setFlag(flagListed)
	for p := dir; p != nil; p = p.Parent {
		if p.has(flagRemoved) {
			return
		}
	}
	for p := dir; p != nil; p = p.Parent {
		p.size.Add(size)
		p.alloc.Add(alloc)
		p.files.Add(files)
		p.dirs.Add(dirs)
	}
}

// SubtreeInfo tells how far the totals of a subtree can be trusted, and
// whether it holds something that must not be moved with it.
type SubtreeInfo struct {
	// Mount is the ID of the node itself or of the first descendant that is
	// a mount point (another filesystem, or on Windows a junction to a
	// volume), or 0 if there is none. Moving the subtree would move the
	// live mount with it.
	Mount uint32 `json:"mount"`
	// Unscanned is set if some directory was never read because the scan
	// was cancelled: the totals are too small.
	Unscanned bool `json:"unscanned"`
	// Unreadable is set if some directory could not be (fully) read: the
	// totals may be too small. Denied is set too if at least one of them
	// was refused for lack of permission.
	Unreadable bool `json:"unreadable"`
	Denied     bool `json:"denied"`
	// Cloud is set if some folder was not read because its listing is in
	// the cloud (a placeholder that reading would download): its contents
	// are not counted.
	Cloud bool `json:"cloud"`
	// Excluded is set if some folder was not read because the user
	// excluded it from scans: its contents are not counted.
	Excluded bool `json:"excluded"`
}

// Subtree inspects the node with the given ID and everything below it.
// It walks the whole subtree, so it is meant for single actions such as
// moving a folder to the trash, not for every row.
func (t *Tree) Subtree(id uint32) (SubtreeInfo, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	n := t.lookup(id)
	if n == nil {
		return SubtreeInfo{}, false
	}
	var info SubtreeInfo
	stack := []*Node{n}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch {
		case n.has(flagMount) || n.has(flagLink) && isVolumeTarget(t.linkTargets[n.ID]):
			if info.Mount == 0 {
				info.Mount = n.ID
			}
			continue
		case n.has(flagLink), n.has(flagFollowed):
			// Moving a link moves the link, not what it points to.
			continue
		}
		if n.has(flagErr) {
			info.Unreadable = true
			info.Denied = info.Denied || n.has(flagDenied)
		}
		if n.IsDir() && !n.has(flagListed) {
			// Why it was not read: skipped on purpose, or not reached
			// before the scan was stopped.
			switch {
			case n.has(flagCloud):
				info.Cloud = true
			case n.has(flagExcluded):
				info.Excluded = true
			default:
				info.Unscanned = true
			}
		}
		stack = append(stack, n.children...)
	}
	return info, true
}

// isVolumeTarget reports whether a Windows junction target is a whole
// volume (a folder mount point such as C:\mnt\usb -> \??\Volume{guid}\, or
// a junction to a drive root): moving the folder that holds it would move
// the mount, and emptying the Recycle Bin could then recurse into it.
func isVolumeTarget(target string) bool {
	if runtime.GOOS != "windows" || target == "" {
		return false
	}
	t := strings.ToLower(target)
	for _, p := range []string{`\??\`, `\\?\`, `\\.\`} {
		t = strings.TrimPrefix(t, p)
	}
	if strings.HasPrefix(t, "volume{") {
		return true
	}
	t = strings.TrimSuffix(t, `\`)
	return len(t) == 2 && t[1] == ':'
}
