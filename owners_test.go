package main

import (
	"context"
	"path/filepath"
	"testing"

	"moraina/internal/configdir"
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
