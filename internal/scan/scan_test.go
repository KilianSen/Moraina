package scan

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func write(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a", "big.bin"), 50_000)
	write(t, filepath.Join(root, "a", "deep", "x", "y", "z.txt"), 1_000)
	write(t, filepath.Join(root, "b", "one.txt"), 2_000)
	write(t, filepath.Join(root, "b", "two.TXT"), 3_000)
	write(t, filepath.Join(root, "top.log"), 500)
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	s, err := Start(root, 1, Options{Workers: 4})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Done()

	p := s.Progress()
	if !p.Done || p.Cancelled {
		t.Fatalf("progress = %+v, want done", p)
	}
	if p.Files != 5 || p.Dirs != 6 || p.Bytes != 56_500 {
		t.Fatalf("files=%d dirs=%d bytes=%d, want 5, 6, 56500", p.Files, p.Dirs, p.Bytes)
	}
	r := s.Tree.Root
	if r.Size() != 56_500 || r.files.Load() != 5 || r.Alloc() < r.Size() {
		t.Fatalf("root size=%d alloc=%d files=%d", r.Size(), r.Alloc(), r.files.Load())
	}

	rows := s.Tree.Rows(map[uint32]bool{0: true}, ModeSize, 2000)
	names := make([]string, 0, len(rows)-1)
	for _, row := range rows[1:] {
		names = append(names, row.Name)
	}
	want := []string{"a", "b", "top.log", "empty"}
	if len(names) != len(want) {
		t.Fatalf("rows = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("rows = %v, want %v", names, want)
		}
	}

	// With a limit of 1, "a" shows big.bin and the root shows only "a"; the rest become "more" rows.
	aID := rows[1].ID
	rows = s.Tree.Rows(map[uint32]bool{0: true, aID: true}, ModeSize, 1)
	if len(rows) != 5 || rows[2].Name != "big.bin" || rows[2].Depth != 2 || rows[3].More != 1 || rows[4].More != 3 {
		t.Fatalf("limited rows = %+v", rows)
	}

	top := s.Tree.TopFiles(0, 2, ModeSize)
	if len(top) != 2 || top[0].Name != "big.bin" || top[1].Name != "two.TXT" {
		t.Fatalf("top files = %+v", top)
	}
	if top[0].Dir != filepath.Join(s.Tree.RootPath, "a") {
		t.Fatalf("top[0].Dir = %q", top[0].Dir)
	}

	exts := s.Tree.Extensions(0, ModeSize)
	if exts[0].Ext != ".bin" || exts[1].Ext != ".txt" || exts[1].Count != 3 || exts[1].Size != 6_000 {
		t.Fatalf("extensions = %+v", exts)
	}

	tm := s.Tree.Treemap(0, ModeSize)
	if tm.V != 56_500 || len(tm.C) != 3 { // "empty" has no size
		t.Fatalf("treemap = %+v", tm)
	}

	big := rows[2].ID
	if anc := s.Tree.Ancestors(big); len(anc) != 2 || anc[0] != 0 || anc[1] != aID {
		t.Fatalf("ancestors = %v", anc)
	}
}

func TestCancel(t *testing.T) {
	root := t.TempDir()
	for i := range 200 {
		write(t, filepath.Join(root, "d", string(rune('a'+i%26)), "f"+string(rune('a'+i/26))), 10)
	}
	s, err := Start(root, 1, Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	s.Cancel()
	<-s.Idle()
	if !s.Progress().Done {
		t.Fatal("not done after cancel")
	}
}

func TestCancelStuckWorker(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "fast", "a.bin"), 100)
	write(t, filepath.Join(root, "slow", "b.bin"), 100)

	entered, release := make(chan struct{}), make(chan struct{})
	slow := func(path string, v *volInfo) ([]entry, error) {
		if filepath.Base(path) == "slow" {
			close(entered)
			<-release // a stalled network share
		}
		return listDirStd(path, v)
	}
	s, err := Start(root, 1, Options{Workers: 2, list: slow})
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	s.Cancel()

	p := s.Progress()
	if !p.Done || !p.Cancelled {
		t.Fatalf("progress right after cancel = %+v, want done and cancelled", p)
	}
	select {
	case <-s.Done():
	default:
		t.Fatal("Done not closed after cancel")
	}
	select {
	case <-s.Idle():
		t.Fatal("Idle closed while a worker is stuck")
	default:
	}

	close(release)
	<-s.Idle()
	if after := s.Progress(); after != p {
		t.Fatalf("progress changed after cancel: %+v, then %+v", p, after)
	}
}

func TestLinkTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "real")
	write(t, filepath.Join(target, "f.bin"), 1_000)
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		// Windows needs developer mode for symlinks; a junction works without.
		if runtime.GOOS != "windows" || exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", link, target).Run() != nil {
			t.Skipf("cannot create a link: %v", err)
		}
	}

	s, err := Start(root, 1, Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	if p := s.Progress(); p.Bytes != 1_000 || p.Alloc < p.Bytes {
		t.Fatalf("progress = %+v, want the file counted once, with alloc", p)
	}
	rows := s.Tree.Rows(map[uint32]bool{0: true}, ModeSize, 100)
	for _, r := range rows[1:] {
		if r.Name != "link" {
			continue
		}
		if !r.Link || r.LinkTarget != target {
			t.Fatalf("link row = %+v, want target %q", r, target)
		}
		return
	}
	t.Fatalf("no link row in %+v", rows)
}
