package scan

import (
	"strings"
	"testing"
)

// TestInsightCompressionNeedsNTFS: compact advice only where NTFS
// compression works (not on ReFS, exFAT, FAT32 or NTFS with clusters over
// 4 KiB); where that cannot be asked, it is given.
func TestInsightCompressionNeedsNTFS(t *testing.T) {
	old := ntfsCompression
	t.Cleanup(func() { ntfsCompression = old })
	tree := buildInsightTree(t, idir("text", ifile("big.csv", 2*gb)))
	for _, c := range []struct {
		ok, known, want bool
	}{{true, true, true}, {false, true, false}, {false, false, true}} {
		ntfsCompression = func(string) (bool, bool) { return c.ok, c.known }
		g := insights(t, tree, InsightOptions{Windows: true})[InsightCompression]
		if got := g.Count > 0; got != c.want {
			t.Errorf("compressible %v known %v: advice %v", c.ok, c.known, got)
		}
	}
	// Off Windows the "already saves" note does not name NTFS.
	tree = buildInsightTree(t, idir("archive", ifile("a.bin", 1*gb).onDisk(400*mb)))
	g := insights(t, tree, InsightOptions{})[InsightCompression]
	if g.Count != 1 || strings.Contains(g.Findings[0].Note, "NTFS") {
		t.Errorf("note off Windows: %+v", g.Findings)
	}
}
