package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/owner"
)

func TestOwners(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.bin"), 10)
	s := &DiskService{}
	sc := s.testScan(t, root)
	rows, err := s.Rows(sc.Generation, []uint32{sc.Tree.Root.ID}, "size")
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	ids := []uint32{rows[0].ID, rows[1].ID, 999999}
	got, err := s.Owners(context.Background(), sc.Generation, ids)
	if err != nil {
		t.Fatal(err)
	}
	if got[rows[0].ID] == "" || got[rows[1].ID] == "" {
		t.Errorf("owners = %v, want both nodes", got)
	}
	if _, ok := got[999999]; ok {
		t.Error("an unknown node has an owner")
	}
	if _, err := s.Owners(context.Background(), sc.Generation+100, ids); err == nil {
		t.Error("Owners of an unknown scan succeeded")
	}
}

// Owners returns once its context is cancelled, also while every read
// hangs.
func TestOwnersCancelled(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.bin"), 10)
	s := &DiskService{}
	sc := s.testScan(t, root)
	rows, err := s.Rows(sc.Generation, []uint32{sc.Tree.Root.ID}, "size")
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	ownerOf = func(string) (string, error) {
		started <- struct{}{}
		<-release
		return "someone", nil
	}
	t.Cleanup(func() { ownerOf = owner.Of })
	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		got map[uint32]string
		err error
	}
	res := make(chan result, 1)
	go func() {
		// One node: one read of ownerOf, done before started, so that the
		// cleanup's write does not race with it.
		got, err := s.Owners(ctx, sc.Generation, []uint32{rows[1].ID})
		res <- result{got, err}
	}()
	<-started
	cancel()
	select {
	case r := <-res:
		if !errors.Is(r.err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", r.err)
		}
		if len(r.got) != 0 {
			t.Errorf("owners = %v, want none", r.got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Owners still waits for the hanging reads")
	}
	close(release) // the reads finish into the map nobody reads
}

func TestRowsBy(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "big.bin"), 300)
	writeFile(t, filepath.Join(root, "sub", "x.bin"), 10)
	s := &DiskService{}
	sc := s.testScan(t, root)
	rows, err := s.RowsBy(sc.Generation, []uint32{sc.Tree.Root.ID}, "size", "dirs")
	if err != nil || len(rows) != 3 || rows[1].Name != "sub" {
		t.Fatalf("rows by folders = %+v, %v; want sub first", rows, err)
	}
}
