package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/mattn/go-runewidth"

	"diskvis/internal/scan"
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
	if r.Size != 56_500 || r.Files != 5 || r.Dirs != 5 || r.Mode != "size" || r.Version != currentVersion() {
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
		{[]string{"bench", "--compare-mft", "--diffs", "-1", root}, exitUsage, "cannot be negative"},
	}
	for _, c := range cases {
		_, errOut, code := runCLI(t, c.args...)
		if code != c.code || !strings.Contains(errOut, c.err) {
			t.Errorf("%v: exit %d, stderr %q; want exit %d with %q", c.args, code, errOut, c.code, c.err)
		}
	}
	// Help asked for goes to stdout, as "diskvis-cli -h" does.
	for _, args := range [][]string{{"scan", "-h"}, {"bench", "-h"}, {"-h"}} {
		out, errOut, code := runCLI(t, args...)
		if code != exitOK || !strings.Contains(out, "Usage:") || errOut != "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
}

// After "--" every argument is the path, even one starting with "-".
func TestDoubleDash(t *testing.T) {
	root := makeTree(t)
	dash := filepath.Join(root, "-dir")
	if err := os.Mkdir(dash, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	out, errOut, code := runCLI(t, "scan", "--quiet", "--", "-dir")
	if code != exitOK || !strings.Contains(out, "-dir") {
		t.Fatalf("scan -- -dir: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if _, errOut, code := runCLI(t, "scan", "--", "a", "b"); code != exitUsage || !strings.Contains(errOut, "expected one path") {
		t.Errorf("two paths after --: exit %d, %q", code, errOut)
	}
}

func TestExcludeFlag(t *testing.T) {
	root := makeTree(t)
	out := mustRun(t, "scan", "--quiet", "--files", "10", "--exclude", "big.bin", "--exclude", "*.log", root)
	if strings.Contains(out, "big.bin") || strings.Contains(out, "top.log") {
		t.Fatalf("excluded files listed:\n%s", out)
	}
}

func TestVersion(t *testing.T) {
	if out := mustRun(t, "--version"); out != "diskvis-cli "+currentVersion()+"\n" {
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

func TestResolveVersion(t *testing.T) {
	bi := func(v string) *debug.BuildInfo { return &debug.BuildInfo{Main: debug.Module{Version: v}} }
	cases := []struct {
		v    string
		bi   *debug.BuildInfo
		ok   bool
		want string
	}{
		{"1.2.3", bi("v9.9.9"), true, "1.2.3"}, // -ldflags wins
		{"dev", bi("v1.4.0"), true, "v1.4.0"},  // go install module@v1.4.0
		{"dev", bi("v0.0.0-20261223010203-abcdef123456+dirty"), true, "v0.0.0-20261223010203-abcdef123456+dirty"},
		{"dev", bi("(devel)"), true, "dev"},
		{"dev", bi(""), true, "dev"},
		{"dev", nil, false, "dev"},
	}
	for _, c := range cases {
		if got := resolveVersion(c.v, c.bi, c.ok); got != c.want {
			t.Errorf("resolveVersion(%q, %+v) = %q, want %q", c.v, c.bi, got, c.want)
		}
	}
}

func TestInterruptExitCode(t *testing.T) {
	root := makeTree(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer
	code := run(ctx, []string{"scan", root}, &stdout, &stderr)
	if code != exitInterrupted || !strings.Contains(stderr.String(), "interrupted") || stdout.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q; want exit 130 and no report", code, stdout.String(), stderr.String())
	}
}

func TestStopWhenDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go stopWhenDone(ctx, func() { close(stopped) })
	select {
	case <-stopped:
		t.Fatal("stopped before the context was done")
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("signal handling not restored after the interrupt")
	}
}

func TestUsageErrorIsOneLine(t *testing.T) {
	root := makeTree(t)
	for _, args := range [][]string{
		{"scan", "--min-size", "lots", root},
		{"scan", "--nope", root},
		{"scan", "--depth", "-2", root},
		{"bench", "--workers", "x", root},
	} {
		_, errOut, code := runCLI(t, args...)
		lines := strings.Split(strings.TrimSpace(errOut), "\n")
		want := `Run "diskvis-cli ` + args[0] + ` -h" for help.`
		if code != exitUsage || len(lines) != 2 || lines[1] != want || strings.Contains(errOut, "-one-file-system") {
			t.Errorf("%v: exit %d, stderr:\n%s\nwant exit 2, one error line and %q", args, code, errOut, want)
		}
	}
	if !strings.Contains(mustRunErr(t, "scan", "--min-size", "lots", root), `invalid value "lots" for flag -min-size: invalid size`) {
		t.Error("the invalid size is not explained")
	}
}

func mustRunErr(t *testing.T, args ...string) string {
	t.Helper()
	_, errOut, _ := runCLI(t, args...)
	return errOut
}

func TestEscapeControl(t *testing.T) {
	cases := map[string]string{
		"plain.txt":            "plain.txt",
		`C:\Users\ümlaut 漢字`:   `C:\Users\ümlaut 漢字`,
		"tab\there":            `tab\there`,
		"new\nline\r":          `new\nline\r`,
		"\x1b[31mred\x1b[0m":   `\x1b[31mred\x1b[0m`,
		"del\x7f":              `del\x7f`,
		"c1\u009bcsi":          `c1\u009bcsi`,
		"bidi\u202etxt.exe":    `bidi\u202etxt.exe`,
		"bad\xffutf8\xc3":      `bad\xffutf8\xc3`,
		"bell\a and nul\x00 x": `bell\x07 and nul\x00 x`,
	}
	for in, want := range cases {
		if got := escapeControl(in); got != want {
			t.Errorf("escapeControl(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTableEscapesNames(t *testing.T) {
	e := &entry{Name: "evil\x1b]0;title\a\nname", Type: "file", Depth: 1}
	if got, want := tableName(e), `  evil\x1b]0;title\x07\nname`; got != want {
		t.Fatalf("tableName = %q, want %q", got, want)
	}
	if runtime.GOOS == "windows" {
		return // Windows file names cannot contain control characters
	}
	root := makeTree(t)
	evil := "a\tb\x1b[2Jc"
	if err := os.WriteFile(filepath.Join(root, evil), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out := mustRun(t, "scan", root)
	if strings.Contains(out, "\x1b") || !strings.Contains(out, `a\tb\x1b[2Jc`) {
		t.Fatalf("control characters reached the table:\n%q", out)
	}
	header, _, _ := strings.Cut(out, "\n")
	for _, line := range strings.Split(out, "\n")[1:6] {
		if strings.Count(line, "\t") > 0 || len(line) < strings.Index(header, "PATH") {
			t.Fatalf("misaligned line %q", line)
		}
	}
}

func TestCSVFormulaInjectionAndBOM(t *testing.T) {
	root := makeTree(t)
	for _, name := range []string{"=HYPERLINK(1).txt", "+1.txt", "-2.txt", "@SUM.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := mustRun(t, "scan", "--csv", "--bom", root)
	if !strings.HasPrefix(out, "\uFEFFsection,") {
		t.Fatalf("no BOM: %q", out[:min(len(out), 20)])
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(out, "\uFEFF"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, r := range rows[1:] {
		name := r[4]
		if strings.ContainsAny(name[:1], "=+-@") {
			t.Errorf("formula cell %q not defused", name)
		}
		if strings.HasPrefix(name, "'") {
			seen++
		}
	}
	if seen != 4 {
		t.Fatalf("defused %d names, want 4:\n%s", seen, out)
	}
	if strings.HasPrefix(mustRun(t, "scan", "--csv", root), "\uFEFF") {
		t.Fatal("BOM without --bom")
	}
	if _, errOut, code := runCLI(t, "scan", "--bom", root); code != exitUsage || !strings.Contains(errOut, "-bom needs -csv") {
		t.Fatalf("--bom without --csv: exit %d, %q", code, errOut)
	}
}

func TestProgressLineFitsTerminal(t *testing.T) {
	p := scan.Progress{Files: 1_234_567, Dirs: 89_012, Bytes: 5 << 40, ElapsedMs: 75_000}
	for _, cols := range []int{80, 120, 40, 10} {
		for _, cur := range []string{
			"",
			"/short",
			"/very/long/" + strings.Repeat("directory/", 30) + "leaf",
			"/wide/" + strings.Repeat("漢字", 60) + "/末尾",
			"/esc/\x1b[2J" + strings.Repeat("x", 100),
		} {
			p.Current = cur
			pl := progressLine{columns: cols}
			line := pl.format(p)
			if w := runewidth.StringWidth(line); w > max(cols-1, 20) {
				t.Errorf("cols %d, current %q: line is %d wide: %q", cols, cur, w, line)
			}
			if strings.ContainsRune(line, '\x1b') {
				t.Errorf("escape sequence in progress line %q", line)
			}
		}
	}
	pl := progressLine{columns: 80}
	p.Current = "/wide/" + strings.Repeat("漢字", 60) + "/末尾"
	if line := pl.format(p); !strings.HasSuffix(line, "/末尾") || !strings.Contains(line, "...") {
		t.Errorf("progress line should end with the current folder: %q", line)
	}
}

// TestJSONStreamMatchesEncoder checks that the streamed JSON is exactly
// what encoding/json would write for the same document.
func TestJSONStreamMatchesEncoder(t *testing.T) {
	root := makeTree(t)
	for _, args := range [][]string{
		{"--depth", "-1", "--files", "2"},
		{"--depth", "-1", "--top", "1", "--min-size", "1KB"},
		{"--depth", "0"},
		{"--flat", "--depth", "-1", "--files", "1"},
	} {
		out := mustRun(t, append([]string{"scan", "--json", root}, args...)...)
		var doc any
		if args[0] == "--flat" {
			doc = &struct {
				*report
				Tree    *entry    `json:"tree,omitempty"`
				Entries []flatRow `json:"entries"`
			}{report: &report{}}
		} else {
			doc = &report{}
		}
		if err := json.Unmarshal([]byte(out), doc); err != nil {
			t.Fatalf("%v: invalid JSON: %v\n%s", args, err, out)
		}
		want, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if out != string(want)+"\n" {
			t.Errorf("%v: streamed JSON differs from encoding/json:\n%s\nwant:\n%s", args, out, want)
		}
	}
}

// A snapshot is binary: "-snapshot -" refuses to write it to a terminal.
func TestSnapshotToTerminalRefused(t *testing.T) {
	root := makeTree(t)
	saved := stdoutIsTerminal
	stdoutIsTerminal = func(io.Writer) bool { return true }
	t.Cleanup(func() { stdoutIsTerminal = saved })
	out, errOut, code := runCLI(t, "scan", "--snapshot", "-", root)
	if code != exitUsage || out != "" || !strings.Contains(errOut, "terminal") {
		t.Errorf("exit %d, stdout %d bytes, stderr %q; want a usage error", code, len(out), errOut)
	}
	// A file name is fine.
	if _, errOut, code := runCLI(t, "scan", "--quiet", "--snapshot", filepath.Join(t.TempDir(), "s"), root); code != exitOK {
		t.Errorf("snapshot to a file with a terminal stdout: exit %d, %q", code, errOut)
	}
}

// closedWriter fails every write as a pipe whose reader has gone.
type closedWriter struct{}

func (closedWriter) Write([]byte) (int, error) {
	return 0, &os.PathError{Op: "write", Path: "|1", Err: errClosedPipe}
}

// When the reader of the output stops (head, Select-Object -First), the
// CLI ends quietly with the status SIGPIPE gives on Unix.
func TestClosedPipeIsQuiet(t *testing.T) {
	root := makeTree(t)
	var errOut bytes.Buffer
	code := run(context.Background(), []string{"scan", "--quiet", root}, closedWriter{}, &errOut)
	if code != exitClosedPipe || errOut.Len() != 0 {
		t.Errorf("exit %d, stderr %q; want exit %d and nothing", code, errOut.String(), exitClosedPipe)
	}
}
