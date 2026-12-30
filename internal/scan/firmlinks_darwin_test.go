package scan

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestMacDataVolumeHere checks the firmlink handling against the Mac the
// test runs on (CI's macOS runner): the data volume must be found, with
// /Users among its firmlinks.
func TestMacDataVolumeHere(t *testing.T) {
	if _, err := os.Lstat(dataVolume); err != nil {
		t.Skipf("no data volume: %v", err)
	}
	fi, err := os.Stat("/") // as Start computes rootDev
	if err != nil {
		t.Fatal(err)
	}
	dataDev, links := macDataVolume(devOf(fi))
	if links == nil {
		t.Fatalf("data volume not recognised (devices: / %d, %s %d)", devOf(fi), dataVolume, lstatDev(t, dataVolume))
	}
	if got := links[filepath.Join(dataVolume, "Users")]; got != "/Users" {
		t.Fatalf("firmlinks = %v, want %s/Users -> /Users", links, dataVolume)
	}
	t.Logf("devices: / %d, data volume %d, dataDev %d; %d firmlinks", devOf(fi), lstatDev(t, dataVolume), dataDev, len(links))
}

func lstatDev(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return devOf(fi)
}

// TestScanRootFirmlinks scans "/" for real, but lists only the folders on
// the way to the data volume's mount point and the firmlink /Users itself,
// so it stays fast: /System/Volumes/Data/Users must be a link to /Users,
// not descended into, and /Users a folder that is (not a mount point).
func TestScanRootFirmlinks(t *testing.T) {
	if _, err := os.Lstat(filepath.Join(dataVolume, "Users")); err != nil {
		t.Skipf("no data volume: %v", err)
	}
	read := map[string]bool{"/": true, "/System": true, "/System/Volumes": true, dataVolume: true, "/Users": true}
	var mu sync.Mutex
	listed := map[string]bool{}
	list := func(path string, v *volInfo) ([]entry, error) {
		if !read[path] {
			return nil, nil
		}
		mu.Lock()
		listed[path] = true
		mu.Unlock()
		return listDir(path, v)
	}
	s, err := Start("/", 1, Options{Workers: 1, OneFileSystem: true, list: list})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	mu.Lock()
	defer mu.Unlock()
	if !listed[dataVolume] || !listed["/Users"] {
		t.Fatalf("listed %v, want %s and /Users read (a one-filesystem scan must cross into the data volume)", listed, dataVolume)
	}
	id, ok := s.Tree.Lookup(filepath.Join(dataVolume, "Users"))
	if !ok {
		t.Fatal("no node for the data volume's Users")
	}
	s.Tree.mu.RLock()
	n, target := s.Tree.nodes[id], s.Tree.linkTargets[id]
	s.Tree.mu.RUnlock()
	if !n.has(flagLink) || target != "/Users" || len(n.children) != 0 {
		t.Fatalf("data volume's Users: flags %#x, target %q, %d children; want a link to /Users", n.flags.Load(), target, len(n.children))
	}
	id, ok = s.Tree.Lookup("/Users")
	if !ok {
		t.Fatal("no node for /Users")
	}
	s.Tree.mu.RLock()
	n = s.Tree.nodes[id]
	s.Tree.mu.RUnlock()
	if n.has(flagLink|flagMount) || !n.has(flagDir) {
		t.Fatalf("/Users: flags %#x, want a folder that is read", n.flags.Load())
	}
}

// TestScanSystemFirmlinks scans /System, a parent of the data volume's
// mount point that holds firmlinks of its own (/System/Library/AssetsV2
// and others), listing only the folders on the way to both paths:
// /System/Library/AssetsV2 must be read and its data volume copy be a
// link to it, while the data volume's Users is read (no firmlink to it is
// in this scan).
func TestScanSystemFirmlinks(t *testing.T) {
	sysLib := filepath.Join(dataVolume, "System", "Library")
	if _, err := os.Lstat(filepath.Join(sysLib, "AssetsV2")); err != nil {
		t.Skipf("no AssetsV2 firmlink: %v", err)
	}
	read := map[string]bool{
		"/System": true, "/System/Library": true, "/System/Volumes": true, dataVolume: true,
		filepath.Join(dataVolume, "System"): true, sysLib: true,
	}
	list := func(path string, v *volInfo) ([]entry, error) {
		if !read[path] {
			return nil, nil
		}
		return listDir(path, v)
	}
	s, err := Start("/System", 1, Options{Workers: 1, OneFileSystem: true, list: list})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	node := func(path string) (*Node, string) {
		t.Helper()
		id, ok := s.Tree.Lookup(path)
		if !ok {
			t.Fatalf("no node for %s", path)
		}
		s.Tree.mu.RLock()
		defer s.Tree.mu.RUnlock()
		return s.Tree.nodes[id], s.Tree.linkTargets[id]
	}
	if n, target := node(filepath.Join(sysLib, "AssetsV2")); !n.has(flagLink) || target != "/System/Library/AssetsV2" {
		t.Fatalf("data volume's AssetsV2: flags %#x, target %q; want a link to /System/Library/AssetsV2", n.flags.Load(), target)
	}
	if n, _ := node("/System/Library/AssetsV2"); n.has(flagLink|flagMount) || !n.has(flagDir) {
		t.Fatalf("/System/Library/AssetsV2: flags %#x, want a folder that is read", n.flags.Load())
	}
	if n, _ := node(filepath.Join(dataVolume, "Users")); n.has(flagLink|flagMount) || !n.has(flagDir) {
		t.Fatalf("data volume's Users: flags %#x, want a folder that is read in a scan of /System", n.flags.Load())
	}
}
