package dupes

import (
	"context"
	"crypto/sha256"
	"os"
	"testing"
	"time"
)

// BenchmarkHash measures SHA-256 alone, the CPU cost per byte read.
func BenchmarkHash(b *testing.B) {
	buf := make([]byte, 1<<20)
	b.SetBytes(int64(len(buf)))
	h := sha256.New()
	for b.Loop() {
		h.Write(buf)
	}
}

// TestThroughput reads the duplicate candidates of DUPES_BENCH_DIR (read
// only) for a while with 1, 2, 4 and 8 readers and reports how fast;
// skipped without it. Later runs profit from the system's file cache.
//
//	DUPES_BENCH_DIR=C:\Users\me\projects go test -run Throughput -v ./internal/dupes
func TestThroughput(t *testing.T) {
	dir := os.Getenv("DUPES_BENCH_DIR")
	if dir == "" {
		t.Skip("set DUPES_BENCH_DIR to a folder to measure")
	}
	const window = 30 * time.Second
	start := time.Now()
	tree := scanned(t, dir)
	t.Logf("scanned %s in %v", dir, time.Since(start).Round(time.Millisecond))
	for _, minSize := range []int64{1 << 20, 1} {
		files := tree.DupCandidates(tree.Root.ID, minSize)
		var total int64
		for _, f := range files {
			total += f.Size
		}
		t.Logf("min %d B: %d candidates, %.0f MiB", minSize, len(files), float64(total)/(1<<20))
		for _, readers := range []int{4, 1, 2, 8} {
			ctx, cancel := context.WithTimeout(context.Background(), window)
			start := time.Now()
			res, _ := Find(ctx, files, Options{Readers: readers})
			cancel()
			d := time.Since(start)
			p := res.Progress
			t.Logf("  %d readers: %6d of %6d reads, %7.0f MiB in %5.1fs: %5.0f MiB/s, %6.0f reads/s; %d groups (%.0f MiB wasted), %d links folded, done=%v",
				readers, p.FilesHashed, p.FilesQueued, float64(p.BytesRead)/(1<<20), d.Seconds(),
				float64(p.BytesRead)/(1<<20)/d.Seconds(), float64(p.FilesHashed)/d.Seconds(),
				p.Groups, float64(p.Wasted)/(1<<20), res.Links, ctx.Err() == nil)
		}
	}
}
