package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeTree creates a small directory tree with known sizes:
//
//	root/            56,500 B, 5 files
//	  a/             51,000 B  (big.bin 50,000, deep/x/z.txt 1,000)
//	  b/              5,000 B  (one.txt 2,000, two.txt 3,000)
//	  top.log           500 B
//	  empty/
func makeTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]int{
		"a/big.bin":      50_000,
		"a/deep/x/z.txt": 1_000,
		"b/one.txt":      2_000,
		"b/two.txt":      3_000,
		"top.log":        500,
	}
	for name, size := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

// runCLI runs the command line and returns stdout, stderr and the exit code.
func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}

func mustRun(t *testing.T, args ...string) string {
	t.Helper()
	out, errOut, code := runCLI(t, args...)
	if code != exitOK {
		t.Fatalf("%v: exit %d, stderr: %s", args, code, errOut)
	}
	return out
}

func TestJSONTree(t *testing.T) {
	root := makeTree(t)
	out := mustRun(t, "scan", "--json", "--depth", "2", "--files", "2", root)
	var r report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if r.Size != 56_500 || r.Files != 5 || r.Dirs != 5 || r.Mode != "size" || r.Version != version {
		t.Fatalf("totals = %+v", r)
	}
	kids := r.Tree.Children
	names := make([]string, 0, len(kids))
	for _, k := range kids {
		names = append(names, k.Name+":"+k.Type)
	}
	if got, want := strings.Join(names, " "), "a:dir b:dir top.log:file empty:dir"; got != want {
		t.Fatalf("children = %q, want %q", got, want)
	}
	a := kids[0]
	if a.Size != 51_000 || a.Files != 2 || a.Percent != 90.27 || a.Path != filepath.Join(r.Root, "a") {
		t.Fatalf("a = %+v", a)
	}
	if len(a.Children) != 2 || a.Children[0].Name != "big.bin" || a.Children[1].Name != "deep" {
		t.Fatalf("a's children = %+v", a.Children)
	}
	if len(a.Children[1].Children) != 0 {
		t.Fatalf("depth 2 listed a third level: %+v", a.Children[1].Children)
	}
	if len(r.Largest) != 2 || filepath.Base(r.Largest[0].Path) != "big.bin" || r.Largest[1].Size != 3_000 {
		t.Fatalf("largest = %+v", r.Largest)
	}
}

func TestJSONFlatTopMinSize(t *testing.T) {
	root := makeTree(t)
	out := mustRun(t, "scan", root, "--json", "--flat", "--top", "1", "--min-size", "1KB")
	var r struct {
		Tree    any       `json:"tree"`
		Entries []flatRow `json:"entries"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if r.Tree != nil {
		t.Fatalf("flat output has a tree: %v", r.Tree)
	}
	// root, a, and one "more" entry for b, top.log and empty.
	if len(r.Entries) != 3 {
		t.Fatalf("entries = %+v", r.Entries)
	}
	if e := r.Entries[1]; e.Name != "a" || e.Depth != 1 {
		t.Fatalf("entry 1 = %+v", e)
	}
	more := r.Entries[2]
	if more.Type != "more" || more.Count != 3 || more.Size != 5_500 || more.Files != 3 || more.Dirs != 2 {
		t.Fatalf("more = %+v", more)
	}
}

func TestCSV(t *testing.T) {
	root := makeTree(t)
	out := mustRun(t, "scan", "--csv", "--depth", "-1", "--files", "1", root)
	rows, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatalf("invalid CSV: %v\n%s", err, out)
	}
	if strings.Join(rows[0], ",") != strings.Join(csvHeader, ",") {
		t.Fatalf("header = %v", rows[0])
	}
	// root + 4 children + a's 2 + deep/x + x/z.txt + b's 2 = 11 tree rows.
	var tree, largest int
	for _, r := range rows[1:] {
		switch r[0] {
		case "tree":
			tree++
		case "largest":
			largest++
			if r[4] != "big.bin" || r[5] != "50000" {
				t.Fatalf("largest row = %v", r)
			}
		}
	}
	if tree != 11 || largest != 1 {
		t.Fatalf("tree rows %d, largest rows %d, want 11 and 1:\n%s", tree, largest, out)
	}
	if r := rows[1]; r[1] != "0" || r[5] != "56500" || r[7] != "100.00" {
		t.Fatalf("root row = %v", r)
	}
}

func TestTable(t *testing.T) {
	root := makeTree(t)
	out := mustRun(t, "scan", "--files", "1", root)
	lines := strings.Split(out, "\n")
	header := lines[0]
	for _, col := range []string{"SIZE", "ON DISK", "%", "FILES", "PATH"} {
		if !strings.Contains(header, col) {
			t.Fatalf("header %q lacks %q", header, col)
		}
	}
	pathCol := strings.Index(header, "PATH")
	want := []string{filepath.Clean(root), "  a" + string(os.PathSeparator), "  b" + string(os.PathSeparator), "  top.log", "  empty" + string(os.PathSeparator)}
	for i, w := range want {
		line := lines[i+1]
		if len(line) < pathCol || line[pathCol:] != w {
			t.Fatalf("line %d = %q, want path %q at column %d\n%s", i+1, line, w, pathCol, out)
		}
	}
	if !strings.Contains(lines[1], "55.2 KB") || !strings.Contains(lines[1], "100.0%") {
		t.Fatalf("root line = %q", lines[1])
	}
	if !strings.Contains(out, "LARGEST FILES") || !strings.Contains(out, filepath.Join("a", "big.bin")) {
		t.Fatalf("no largest files:\n%s", out)
	}
	if !strings.Contains(out, "5 files, 5 folders, 55.2 KB") {
		t.Fatalf("no summary:\n%s", out)
	}
}

func TestExitCodes(t *testing.T) {
	root := makeTree(t)
	cases := []struct {
		args []string
		code int
		err  string
	}{
		{nil, exitUsage, "Usage:"},
		{[]string{"frobnicate"}, exitUsage, `unknown command "frobnicate"`},
		{[]string{"scan", "--mode", "fast", root}, exitUsage, "-mode must be size or alloc"},
		{[]string{"scan", "--json", "--csv", root}, exitUsage, "cannot be combined"},
		{[]string{"scan", "--flat", root}, exitUsage, "-flat needs -json"},
		{[]string{"scan", "--nope", root}, exitUsage, "flag provided but not defined"},
		{[]string{"scan", "--min-size", "lots", root}, exitUsage, "invalid size"},
		{[]string{"scan", root, root}, exitUsage, "expected one path"},
		{[]string{"scan", filepath.Join(root, "missing")}, exitError, "diskvis-cli:"},
		{[]string{"scan", filepath.Join(root, "top.log")}, exitError, "is not a directory"},
		{[]string{"scan", "-h"}, exitOK, "Usage: diskvis-cli scan"},
	}
	for _, c := range cases {
		_, errOut, code := runCLI(t, c.args...)
		if code != c.code || !strings.Contains(errOut, c.err) {
			t.Errorf("%v: exit %d, stderr %q; want exit %d with %q", c.args, code, errOut, c.code, c.err)
		}
	}
}

func TestVersion(t *testing.T) {
	if out := mustRun(t, "--version"); out != "diskvis-cli dev\n" {
		t.Fatalf("version = %q", out)
	}
}

func TestBench(t *testing.T) {
	root := makeTree(t)
	out := mustRun(t, "bench", "--std-lister", root)
	for _, want := range []string{"5 files, 5 dirs", "std lister", "queries: rows", "Largest files:", "big.bin"} {
		if !strings.Contains(out, want) {
			t.Fatalf("bench output lacks %q:\n%s", want, out)
		}
	}
}
