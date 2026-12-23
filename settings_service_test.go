package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"diskvis/internal/scan"
	"diskvis/internal/settings"
)

// testService returns a service whose settings live in a temporary config
// folder, never the user's.
func testService(t *testing.T) (*DiskService, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DISKVIS_CONFIG_DIR", dir)
	store, err := settings.Open(filepath.Join(dir, settings.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return &DiskService{prefs: store}, dir
}

func writeFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScanOptionsFromSettings(t *testing.T) {
	s, _ := testService(t)
	if o := s.scanOptions(); !o.OneFileSystem || o.ReadCloud || o.FollowLinks || o.Exclude != nil || o.Workers != 0 {
		t.Fatalf("default options = %+v", o)
	}
	v := s.GetSettings()
	v.Scan.CrossFilesystems = true
	v.Scan.SkipCloud = false
	v.Scan.FollowLinks = true
	v.Scan.Workers = 3
	v.Scan.Exclude = []string{"*.tmp"}
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	o := s.scanOptions()
	if o.OneFileSystem || !o.ReadCloud || !o.FollowLinks || o.Exclude == nil || o.Workers != 3 || o.Rules == nil {
		t.Fatalf("options = %+v", o)
	}
}

func TestReopenLastAndCommandLine(t *testing.T) {
	s, _ := testService(t)
	root := t.TempDir()
	sc, err := scan.Start(root, 1, s.scanOptions())
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	s.scanStarted(sc)
	if got := s.GetSettings().Scan.LastPath; got != root {
		t.Fatalf("last path = %q, want %q", got, root)
	}
	if p := s.initialScanPath(); p != "" {
		t.Fatalf("reopened %q with the setting off", p)
	}
	v := s.GetSettings()
	v.Scan.ReopenLast = true
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	if p := s.initialScanPath(); p != root {
		t.Fatalf("initial path = %q, want %q", p, root)
	}
	s.startPath = filepath.Join(root, "given")
	if p := s.initialScanPath(); p != s.startPath {
		t.Fatalf("the command line did not win: %q", p)
	}
}

func TestProtectedAndIgnored(t *testing.T) {
	s, _ := testService(t)
	root := t.TempDir()
	for _, p := range []string{"a", "b"} {
		writeFile(t, filepath.Join(root, p, "package.json"), 1)
		writeFile(t, filepath.Join(root, p, "package-lock.json"), 1)
		writeFile(t, filepath.Join(root, p, "node_modules", "x.js"), 100)
	}
	sc, err := scan.Start(root, 1, s.scanOptions())
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	s.scan = sc

	v := s.GetSettings()
	v.FileActions.Protected = []string{filepath.Join(root, "a", "node_modules")}
	v.Cleanup.Ignored = []string{filepath.Join(root, "b", "node_modules")}
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	aID, _ := sc.Tree.Lookup(filepath.Join(root, "a"))
	cands, err := s.PrepareTrash(1, []uint32{aID})
	if err != nil || len(cands) != 1 || !strings.Contains(cands[0].Refused, "protected") {
		t.Fatalf("PrepareTrash = %+v, %v", cands, err)
	}
	res := s.Trash(1, []uint32{aID})
	if res[0].OK || !strings.Contains(res[0].Error, "protected") {
		t.Fatalf("Trash = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "a")); err != nil {
		t.Fatal("the protected folder's parent was moved")
	}
	groups, err := s.Cleanup(0, "size")
	if err != nil || len(groups) != 1 || groups[0].Count != 1 || !strings.Contains(groups[0].Items[0].Path, filepath.Join(root, "a")) {
		t.Fatalf("cleanup = %+v, %v; want only a/node_modules", groups, err)
	}
}

func TestDisabledAndUserRules(t *testing.T) {
	s, dir := testService(t)
	info := s.CleanupRules()
	if info.Path != filepath.Join(dir, userRulesFile) || len(info.Errors) != 0 || info.UserRules != 0 {
		t.Fatalf("info = %+v", info)
	}
	builtin := len(info.Rules)
	writeFile(t, info.Path, 0)
	user := `[{"id": "mine", "name": "Mine", "safety": "safe", "description": "d", "match": {"dirs": ["mine"]}},
	          {"id": "broken"}]`
	if err := os.WriteFile(info.Path, []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}
	info = s.CleanupRules()
	if info.UserRules != 1 || len(info.Errors) != 1 || len(info.Rules) != builtin+1 {
		t.Fatalf("with user rules: %d rules, %d user, errors %q", len(info.Rules), info.UserRules, info.Errors)
	}
	v := s.GetSettings()
	v.Cleanup.DisabledRules = []string{"mine", info.Rules[0].ID}
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Rules()); n != builtin-1 {
		t.Fatalf("Rules() with two disabled = %d, want %d", n, builtin-1)
	}
	if n := len(s.CleanupRules().Rules); n != builtin+1 {
		t.Fatalf("CleanupRules lists %d, want all %d", n, builtin+1)
	}
}
