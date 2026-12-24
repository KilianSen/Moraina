package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"moraina/internal/scan"
)

// Matches of a noTrash rule, and anything inside them, are refused by the
// backend, whichever view asks.
func TestNoTrashRuleRefused(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("uses the windows-old rule")
	}
	s, _ := testService(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Windows.old", "Windows", "x.dll"), 10)
	writeFile(t, filepath.Join(root, "other.txt"), 10)
	sc, err := scan.Start(root, s.nextGeneration(), s.scanOptions())
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	if _, err := s.install(sc, 0); err != nil {
		t.Fatal(err)
	}
	old, _ := sc.Tree.Lookup(filepath.Join(root, "Windows.old"))
	inner, _ := sc.Tree.Lookup(filepath.Join(root, "Windows.old", "Windows", "x.dll"))
	other, _ := sc.Tree.Lookup(filepath.Join(root, "other.txt"))
	cands, err := s.PrepareTrash(sc.Generation, []uint32{old, inner, other})
	if err != nil || len(cands) != 3 {
		t.Fatalf("PrepareTrash = %+v, %v", cands, err)
	}
	for _, c := range cands {
		refused := strings.Contains(c.Refused, "does not move it to the trash")
		if want := c.Item.ID != other; refused != want {
			t.Errorf("%s: refused %q, want refusal %v", c.Item.Name, c.Refused, want)
		}
	}
	res := s.Trash(sc.Generation, []uint32{old})
	if len(res) != 1 || res[0].OK {
		t.Fatalf("Trash = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "Windows.old")); err != nil {
		t.Fatal("Windows.old was moved")
	}
}
