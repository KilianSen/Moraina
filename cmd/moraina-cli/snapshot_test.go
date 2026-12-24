package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"moraina/internal/snapshot"
)

func TestSnapshotToStdout(t *testing.T) {
	root := makeTree(t)
	out := mustRun(t, "scan", "--snapshot", "-", root)
	tr, meta, err := snapshot.Load(bytes.NewReader([]byte(out)))
	if err != nil {
		t.Fatal(err)
	}
	if meta.Files != 5 || meta.Bytes != 56_500 || tr.Root.Size() != 56_500 || meta.Host == "" {
		t.Fatalf("meta %+v, root size %d", meta, tr.Root.Size())
	}
	if !strings.HasPrefix(meta.Generator, "moraina-cli") {
		t.Errorf("generator %q", meta.Generator)
	}
}

func TestSnapshotToFile(t *testing.T) {
	root := makeTree(t)
	path := filepath.Join(t.TempDir(), "out")
	out := mustRun(t, "scan", "--snapshot", path, root)
	if !strings.Contains(out, "top.log") {
		t.Errorf("no report with a snapshot file:\n%s", out)
	}
	if _, err := os.Stat(path + snapshot.Ext); err != nil {
		t.Fatal(err)
	}
	if _, _, code := runCLI(t, "scan", "--snapshot", "-", "--json", root); code != exitUsage {
		t.Errorf("--snapshot - --json: exit %d, want %d", code, exitUsage)
	}
}

func TestImportJSONReport(t *testing.T) {
	root := makeTree(t)
	for _, depth := range []string{"-1", "1"} {
		out := mustRun(t, "scan", "--json", "--depth", depth, "--top", "2", root)
		tr, meta, err := snapshot.ImportJSON(strings.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		if tr.Root.Size() != 56_500 || meta.RootPath == "" || meta.Host != "" {
			t.Errorf("depth %s: root size %d, meta %+v", depth, tr.Root.Size(), meta)
		}
	}
	if _, _, err := snapshot.ImportJSON(strings.NewReader(`{"root": "x"}`)); err == nil {
		t.Error("a report without a tree was imported")
	}
}
