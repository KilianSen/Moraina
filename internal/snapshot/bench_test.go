package snapshot

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"testing"
	"time"

	"diskvis/internal/scan"
)

// synthetic builds a tree of about fanout² × files nodes. variant changes
// some files: with variant > 0, 10% grow, 1% are gone and 1% are new.
func synthetic(tb testing.TB, fanout, files int, variant uint64) *scan.Tree {
	tb.Helper()
	rng := rand.New(rand.NewPCG(1, 2))
	vary := rand.New(rand.NewPCG(variant, 3))
	var recs []scan.Record
	dir := func(name string, children int) {
		recs = append(recs, scan.Record{Name: name, Flags: scan.RecDir | scan.RecListed, Children: children, MTime: 1_700_000_000})
	}
	dir("root", fanout)
	for i := range fanout {
		dir(fmt.Sprintf("Folder %03d", i), fanout)
		for j := range fanout {
			var kids []scan.Record
			for k := range files {
				size := int64(rng.ExpFloat64() * 200_000)
				mtime := 1_700_000_000 + rng.Int64N(30_000_000)
				if variant > 0 {
					switch r := vary.IntN(100); {
					case r == 0:
						continue // gone
					case r < 11:
						size += 50_000
					}
				}
				kids = append(kids, scan.Record{Name: fmt.Sprintf("file-%05d.dat", k), Size: size, Alloc: (size + 4095) &^ 4095, MTime: mtime})
				if variant > 0 && vary.IntN(100) == 0 {
					kids = append(kids, scan.Record{Name: fmt.Sprintf("file-%05d.new", k), Size: 1000, Alloc: 4096, MTime: mtime})
				}
			}
			dir(fmt.Sprintf("sub-%04d", j), len(kids))
			recs = append(recs, kids...)
		}
	}
	i := 0
	t, err := scan.Build("C:\\synthetic", func(r *scan.Record) error {
		*r = recs[i]
		i++
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	return t
}

func heapMiB() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc >> 20
}

// TestBenchmarkSnapshot measures saving, loading and comparing a 1M-node
// tree. Run with DISKVIS_BENCH=1 go test -run BenchmarkSnapshot -v.
func TestBenchmarkSnapshot(t *testing.T) {
	if os.Getenv("DISKVIS_BENCH") == "" {
		t.Skip("set DISKVIS_BENCH=1")
	}
	tr := synthetic(t, 50, 400, 0)
	nodes := tr.Count()
	meta := Meta{RootPath: tr.RootPath, Host: "bench", OS: "windows"}
	for _, level := range []int{gzip.BestSpeed, gzip.DefaultCompression, gzip.BestCompression} {
		Level = level
		var b bytes.Buffer
		start := time.Now()
		if err := Write(context.Background(), &b, tr, meta); err != nil {
			t.Fatal(err)
		}
		t.Logf("gzip level %d: write %v, %.1f MiB", level, time.Since(start), float64(b.Len())/(1<<20))
	}
	Level = gzip.BestSpeed
	var buf bytes.Buffer
	start := time.Now()
	if err := Write(context.Background(), &buf, tr, meta); err != nil {
		t.Fatal(err)
	}
	t.Logf("nodes %d: write %v, %.1f MiB (%.1f bytes/node)", nodes, time.Since(start), float64(buf.Len())/(1<<20), float64(buf.Len())/float64(nodes))
	data := buf.Bytes()
	tr = nil //nolint:wastedassign // free it before measuring the load
	before := heapMiB()
	start = time.Now()
	loaded, _, err := Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("load %v, heap +%d MiB", time.Since(start), heapMiB()-before)
	runtime.KeepAlive(loaded)
	loaded = nil //nolint:ineffassign,wastedassign // free it

	cur := synthetic(t, 50, 400, 7)
	before = heapMiB()
	start = time.Now()
	d, _, err := Compare(cur, bytes.NewReader(data), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("compare %v, heap +%d MiB", time.Since(start), heapMiB()-before)
	runtime.KeepAlive(d)
	start = time.Now()
	g := d.GrewMost(0, 1000, scan.ModeSize)
	t.Logf("grew most (%d) %v", len(g), time.Since(start))
	c, _ := d.Change(0)
	t.Logf("root change %+v", c)
}

// TestBenchmarkRealScan measures a real folder, read-only:
// DISKVIS_BENCH_DIR=C:\Users go test -run BenchmarkRealScan -v.
func TestBenchmarkRealScan(t *testing.T) {
	dir := os.Getenv("DISKVIS_BENCH_DIR")
	if dir == "" {
		t.Skip("set DISKVIS_BENCH_DIR")
	}
	start := time.Now()
	sc := scanDir(t, dir)
	t.Logf("scan %v: %+v", time.Since(start), sc.Progress())
	var buf bytes.Buffer
	start = time.Now()
	if err := Write(context.Background(), &buf, sc.Tree, MetaFor(sc, "bench")); err != nil {
		t.Fatal(err)
	}
	nodes := sc.Tree.Count()
	t.Logf("nodes %d: write %v, %.1f MiB (%.1f bytes/node)", nodes, time.Since(start), float64(buf.Len())/(1<<20), float64(buf.Len())/float64(nodes))
	start = time.Now()
	if _, _, err := Load(bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatal(err)
	}
	t.Logf("load %v", time.Since(start))
	start = time.Now()
	d, _, err := Compare(sc.Tree, bytes.NewReader(buf.Bytes()), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("compare with itself %v", time.Since(start))
	if c, _ := d.Change(sc.Tree.Root.ID); c.Size != 0 || c.Files != 0 {
		t.Errorf("a scan compared with itself changed: %+v", c)
	}
}
