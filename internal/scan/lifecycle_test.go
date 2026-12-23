package scan

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestCancelAfterFinish(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.bin"), 10)
	s, err := Start(root, 1, Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	s.Cancel()
	if p := s.Progress(); !p.Done || p.Cancelled {
		t.Fatalf("progress = %+v, want done and not cancelled", p)
	}
}

func TestUnreadableEntryFlagsDir(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "d", "a.bin"), 10)
	list := func(path string, v *volInfo) ([]entry, error) {
		es, err := listDirStd(path, v)
		if filepath.Base(path) == "d" {
			return es, os.ErrPermission // as if an entry could not be stat'ed
		}
		return es, err
	}
	s, err := Start(root, 1, Options{Workers: 2, list: list})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	if p := s.Progress(); p.Errors != 1 || p.Files != 1 {
		t.Fatalf("progress = %+v, want one error and the file", p)
	}
}

func TestFirmlinksUnder(t *testing.T) {
	p := filepath.FromSlash
	links := map[string]string{
		p("/System/Volumes/Data/Users"):        p("/Users"),
		p("/System/Volumes/Data/Applications"): p("/Applications"),
	}
	if got := firmlinksUnder(p("/"), links); len(got) != 2 {
		t.Fatalf("scan of /: %v", got)
	}
	if got := firmlinksUnder(p("/System"), links); len(got) != 0 {
		t.Fatalf("scan of /System must count the data volume: %v", got)
	}
	fallback := map[string]string{p("/System/Volumes/Data"): ""}
	if got := firmlinksUnder("/", fallback); len(got) != 1 {
		t.Fatalf("fallback for /: %v", got)
	}
	if got := firmlinksUnder(p("/System/Volumes"), fallback); len(got) != 0 {
		t.Fatalf("fallback for /System/Volumes: %v", got)
	}
}

func TestInside(t *testing.T) {
	sep := string(filepath.Separator)
	root := sep + "a"
	for _, c := range []struct {
		path string
		want bool
	}{{root, true}, {root + sep + "b", true}, {sep + "ab", false}, {sep + "b", false}} {
		if got := inside(root, c.path); got != c.want {
			t.Errorf("inside(%q, %q) = %v", root, c.path, got)
		}
	}
	if !inside(sep, sep+"x") {
		t.Error("everything is inside the filesystem root")
	}
}

func TestStopAt(t *testing.T) {
	s := &Scan{rootDev: 1, pseudo: map[string]bool{"/proc": true, "/data": false}}
	if s.stopAt(1, 2, "/data") || !s.stopAt(1, 2, "/proc") || s.stopAt(2, 2, "/proc") {
		t.Fatal("crossing filesystems: stop only at kernel filesystems")
	}
	s.opts.OneFileSystem = true
	if !s.stopAt(1, 2, "/data") || s.stopAt(1, 1, "/x") {
		t.Fatal("one filesystem: stop at every other device")
	}
}

// TestQueriesWhileScanning runs every query while the scanner attaches
// directories, for the race detector.
func TestQueriesWhileScanning(t *testing.T) {
	root := t.TempDir()
	for i := range 300 {
		write(t, filepath.Join(root, "d"+strconv.Itoa(i%7), "e"+strconv.Itoa(i%13), "f"+strconv.Itoa(i)+".TXT"), i)
	}
	s, err := Start(root, 1, Options{Workers: 8})
	if err != nil {
		t.Fatal(err)
	}
	for {
		tr := s.Tree
		tr.Rows(map[uint32]bool{0: true, 1: true, 2: true}, ModeSize, 3)
		tr.Treemap(0, ModeAlloc)
		tr.TopFiles(0, 5, ModeSize)
		tr.Extensions(0, ModeSize)
		tr.Cleanup(0, ModeSize, time.Now())
		tr.SortedChildren(0, ModeSize)
		select {
		case <-s.Idle():
			if p := s.Progress(); p.Files != 300 {
				t.Fatalf("progress = %+v", p)
			}
			return
		default:
		}
	}
}
