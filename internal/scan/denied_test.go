package scan

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestDeniedCounted counts folders denied by permission separately from
// other errors, and remembers the first of them by path.
func TestDeniedCounted(t *testing.T) {
	root := t.TempDir()
	for i := range maxDeniedPaths + 5 {
		write(t, filepath.Join(root, fmt.Sprintf("denied%02d", i), "a.bin"), 1)
	}
	write(t, filepath.Join(root, "broken", "a.bin"), 1)
	list := func(path string, v *volInfo) ([]entry, error) {
		name := filepath.Base(path)
		switch {
		case name == "broken":
			return nil, &fs.PathError{Op: "readdir", Path: path, Err: io.ErrUnexpectedEOF}
		case len(name) > 6 && name[:6] == "denied":
			return nil, &fs.PathError{Op: "open", Path: path, Err: os.ErrPermission}
		}
		return listDirStd(path, v)
	}
	s, err := Start(root, 1, Options{Workers: 4, list: list})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	p := s.Progress()
	if p.Errors != maxDeniedPaths+6 || p.Denied != maxDeniedPaths+5 {
		t.Fatalf("progress = %+v, want %d errors of which %d denied", p, maxDeniedPaths+6, maxDeniedPaths+5)
	}
	if got := s.DeniedPaths(100); len(got) != maxDeniedPaths {
		t.Fatalf("DeniedPaths(100) = %d paths, want %d", len(got), maxDeniedPaths)
	}
	got := s.DeniedPaths(3)
	if len(got) != 3 {
		t.Fatalf("DeniedPaths(3) = %v", got)
	}
	for _, d := range got {
		if filepath.Dir(d) != root {
			t.Errorf("denied path %s is not a folder of the root", d)
		}
	}
	if s.DeniedPaths(-1) == nil || len(s.DeniedPaths(-1)) != 0 {
		// An empty, non-nil list keeps the JSON an array.
		t.Errorf("DeniedPaths(-1) = %#v, want empty", s.DeniedPaths(-1))
	}
}

func TestIsPermission(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{os.ErrPermission, true},
		{&fs.PathError{Op: "open", Path: "x", Err: fs.ErrPermission}, true},
		{&fs.PathError{Op: "open", Path: "x", Err: fs.ErrNotExist}, false},
		{errors.New("other"), false},
	} {
		if got := IsPermission(tc.err); got != tc.want {
			t.Errorf("IsPermission(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
