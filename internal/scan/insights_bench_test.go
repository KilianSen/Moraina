package scan

import (
	"fmt"
	"testing"
)

// benchInsightTree is a tree shaped like a home folder: many folders of a
// few dozen files with numbered names (photos, frames, logs) and plain
// ones, about 400k nodes.
func benchInsightTree(b *testing.B) *Tree {
	b.Helper()
	top := make([]ifake, 0, 40)
	for i := range 40 {
		mid := make([]ifake, 0, 100)
		for j := range 100 {
			files := make([]ifake, 0, 40)
			for k := range 40 {
				switch k % 4 {
				case 0:
					files = append(files, ifile(fmt.Sprintf("IMG_%04d.JPG", k), 3*mb))
				case 1:
					files = append(files, ifile(fmt.Sprintf("frame_%d_%d.png", j, k), 200<<10))
				case 2:
					files = append(files, ifile(fmt.Sprintf("app.log.%d", k), 1<<10))
				default:
					files = append(files, ifile(fmt.Sprintf("notes-%c.txt", 'a'+k%26), 4<<10))
				}
			}
			mid = append(mid, idir(fmt.Sprintf("d%d", j), files...))
		}
		top = append(top, idir(fmt.Sprintf("t%d", i), mid...))
	}
	return buildInsightTree(b, top...)
}

func BenchmarkInsights(b *testing.B) {
	tree := benchInsightTree(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if res := tree.Insights(tree.Root.ID, ModeSize, insightNow, InsightOptions{Windows: true}); res == nil || res.Partial {
			b.Fatal("no full result")
		}
	}
}
