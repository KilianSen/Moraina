package scan

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCleanup(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "web", "package.json"), 10)
	write(t, filepath.Join(root, "web", "package-lock.json"), 10)
	write(t, filepath.Join(root, "web", "node_modules", "a", "index.js"), 1_000)
	// A nested node_modules is part of the outer match, not a match of its own.
	write(t, filepath.Join(root, "web", "node_modules", "a", "package.json"), 10)
	write(t, filepath.Join(root, "web", "node_modules", "a", "node_modules", "b", "index.js"), 2_000)
	write(t, filepath.Join(root, "old", "package.json"), 10)
	write(t, filepath.Join(root, "old", "yarn.lock"), 10)
	write(t, filepath.Join(root, "old", "node_modules", "c", "index.js"), 500)
	write(t, filepath.Join(root, "py", "requirements.txt"), 10)
	write(t, filepath.Join(root, "py", ".venv", "pyvenv.cfg"), 100)
	write(t, filepath.Join(root, "py", ".venv", "lib", "x.py"), 400)
	write(t, filepath.Join(root, "dl", "bvh.zip"), 3_000)
	write(t, filepath.Join(root, "dl", "bvh", "a.bvh"), 50)
	write(t, filepath.Join(root, "dl", "Win11.iso"), 4_000)
	write(t, filepath.Join(root, "dl", "notes.txt"), 10)

	// Age the whole "old" project so that its node_modules counts as stale.
	past := time.Now().Add(-2 * StaleAfter)
	for _, p := range []string{"old/node_modules/c/index.js", "old/node_modules/c", "old/node_modules"} {
		if err := os.Chtimes(filepath.Join(root, p), past, past); err != nil {
			t.Fatal(err)
		}
	}

	s, err := Start(root, 1, Options{Workers: 4})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Done()

	groups := s.Tree.Cleanup(0, ModeSize, time.Now())
	byID := map[string]CleanupGroup{}
	order := make([]string, 0, len(groups))
	for _, g := range groups {
		byID[g.Rule.ID] = g
		order = append(order, g.Rule.ID)
	}
	want := []string{"disk-images", "node-modules", "extracted-archive", "python-venv"}
	if len(order) != len(want) {
		t.Fatalf("groups = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("groups = %v, want %v (largest first)", order, want)
		}
	}

	nm := byID["node-modules"]
	if nm.Count != 2 || nm.Size != 3_510 || nm.Stale != 1 || nm.StaleSize != 500 {
		t.Fatalf("node_modules group = %+v", nm)
	}
	if len(nm.Items) != 2 || nm.Items[0].Path != filepath.Join(root, "web", "node_modules") || !nm.Items[0].IsDir {
		t.Fatalf("node_modules items = %+v", nm.Items)
	}
	if nm.Items[1].Newest > past.Unix()+1 || nm.Newest < time.Now().Add(-time.Hour).Unix() {
		t.Fatalf("newest: group %d, old item %d", nm.Newest, nm.Items[1].Newest)
	}
	if v := byID["python-venv"]; v.Count != 1 || v.Size != 500 || v.Rule.Safety != "rebuildable" {
		t.Fatalf("venv group = %+v", v)
	}
	if a := byID["extracted-archive"]; a.Count != 1 || a.Items[0].Path != filepath.Join(root, "dl", "bvh.zip") {
		t.Fatalf("archive group = %+v", a)
	}

	// Scoped to one folder, only its matches count; the tree rows carry the tag.
	webID := s.Tree.Root.children[0].ID
	for _, c := range s.Tree.Root.children {
		if c.Name == "web" {
			webID = c.ID
		}
	}
	scoped := s.Tree.Cleanup(webID, ModeSize, time.Now())
	if len(scoped) != 1 || scoped[0].Rule.ID != "node-modules" || scoped[0].Count != 1 {
		t.Fatalf("scoped groups = %+v", scoped)
	}
	rows := s.Tree.Rows(map[uint32]bool{0: true, webID: true}, ModeSize, 100)
	tagged := 0
	for _, r := range rows {
		if r.Tag != 0 {
			tagged++
			if rule, _ := s.Tree.rules.Rule(r.Tag); r.Name != "node_modules" || rule.ID != "node-modules" {
				t.Fatalf("tagged row = %+v", r)
			}
		}
	}
	if tagged != 1 {
		t.Fatalf("%d tagged rows, want 1", tagged)
	}
}

// TestCleanupRecycleBinCommand checks that the Recycle Bin's command
// empties the bins of the drives matched, not of every drive.
func TestCleanupRecycleBinCommand(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the Recycle Bin rule is Windows-only")
	}
	tree := buildInsightTree(t, idir("$Recycle.Bin", ifile("x", 10)).tagged("recycle-bin"))
	for _, g := range tree.Cleanup(tree.Root.ID, ModeSize, insightNow) {
		if g.Rule.ID == "recycle-bin" {
			if g.Rule.Command != "Clear-RecycleBin -DriveLetter C" || !g.Rule.NoTrash {
				t.Fatalf("recycle-bin = %+v", g.Rule)
			}
			return
		}
	}
	t.Fatal("no recycle-bin group")
}
