package scan

import (
	"path/filepath"
	"testing"
)

// A link to /proc is not followed: its kcore alone claims 128 TiB.
func TestFollowProc(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.bin"), 100)
	mklink(t, "/proc", filepath.Join(root, "proc"))
	s := scanned(t, root, Options{FollowLinks: true})
	if k := children(s)["proc"]; k.Followed || !k.Link {
		t.Fatalf("proc = %+v, want an unfollowed link", k)
	}
	if p := s.Progress(); p.Bytes != 100 {
		t.Errorf("bytes = %d, want 100", p.Bytes)
	}
}
