package scan

import (
	"context"
	"errors"
	"iter"
	"os"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"
)

// TestLockHoldMeasure measures how long a writer (a live refresh commit,
// Remove) and a reader behind it wait while Export or NewDiff runs over a
// large tree. Set DISKVIS_LOCK_NODES to run it.
func TestLockHoldMeasure(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("DISKVIS_LOCK_NODES"))
	if n == 0 {
		t.Skip("set DISKVIS_LOCK_NODES")
	}
	tr := syntheticTree(n)
	base := syntheticTree(n)
	measure := func(name string, run func()) {
		done := make(chan time.Duration)
		go func() {
			start := time.Now()
			run()
			done <- time.Since(start)
		}()
		time.Sleep(50 * time.Millisecond)
		start := time.Now()
		wrote := make(chan time.Duration)
		go func() {
			tr.lockW()
			d := time.Since(start)
			tr.unlockW()
			wrote <- d
		}()
		time.Sleep(5 * time.Millisecond)
		rstart := time.Now()
		tr.mu.RLock()
		read := time.Since(rstart)
		tr.mu.RUnlock()
		w := <-wrote
		t.Logf("%s over %d nodes took %v: writer waited %v, reader behind it %v", name, n, <-done, w, read)
	}
	measure("Export", func() {
		_ = tr.Export(context.Background(), func(*Record) error { return nil })
	})
	measure("NewDiff", func() {
		next, stop := iter.Pull(func(yield func(Record) bool) {
			_ = base.Export(context.Background(), func(rec *Record) error {
				if !yield(*rec) {
					return errStopTest
				}
				return nil
			})
		})
		defer stop()
		_, err := NewDiff(tr, true, func(rec *Record) error {
			r, ok := next()
			if !ok {
				return errStopTest
			}
			*rec = r
			return nil
		})
		if err != nil {
			t.Error(err)
		}
	})
}

var errStopTest = errors.New("stop")

// waitQueued returns once a writer is waiting for mu, which the caller
// holds for reading: TryRLock fails from then on.
func waitQueued(mu *sync.RWMutex) {
	for mu.TryRLock() {
		mu.RUnlock()
		runtime.Gosched()
	}
}

// TestExportLetsWritersIn: a writer waiting while Export runs gets in long
// before the export is done, and the records still describe a tree.
func TestExportLetsWritersIn(t *testing.T) {
	tr := syntheticTree(3 * yieldEvery)
	wrote := make(chan struct{})
	count := 0
	var dirs []int // children still expected per open folder
	err := tr.Export(context.Background(), func(rec *Record) error {
		count++
		if count == 10 {
			go func() {
				tr.lockW()
				tr.Root.children = nil // what a refresh does: a new slice
				tr.unlockW()
				close(wrote)
			}()
			waitQueued(&tr.mu)
		}
		for len(dirs) > 0 && dirs[len(dirs)-1] == 0 {
			dirs = dirs[:len(dirs)-1]
		}
		if len(dirs) > 0 {
			dirs[len(dirs)-1]--
		}
		if rec.Flags&RecDir != 0 {
			dirs = append(dirs, rec.Children)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-wrote:
	default:
		t.Fatal("the writer waited for the whole export")
	}
	if want := 3*yieldEvery + 1; count < want {
		t.Errorf("exported %d records, want %d", count, want)
	}
	for _, d := range dirs {
		if d != 0 {
			t.Fatalf("records do not describe a tree: %v children missing", dirs)
		}
	}
}

// TestNewDiffHoldsWritersNotReaders: while NewDiff runs, a writer waits,
// but a reader that comes after it does not wait behind it.
func TestNewDiffHoldsWritersNotReaders(t *testing.T) {
	tr := syntheticTree(1000)
	base := syntheticTree(1000)
	var recs []Record
	if err := base.Export(context.Background(), func(rec *Record) error {
		recs = append(recs, *rec)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wrote := make(chan struct{})
	i := 0
	_, err := NewDiff(tr, true, func(rec *Record) error {
		if i == 10 {
			go func() {
				tr.lockW()
				tr.unlockW()
				close(wrote)
			}()
			waitQueued(&tr.hold) // NewDiff holds hold, so the writer waits there
			read := make(chan struct{})
			go func() {
				tr.mu.RLock()
				defer tr.mu.RUnlock()
				close(read)
			}()
			select {
			case <-read:
			case <-time.After(5 * time.Second):
				t.Fatal("a reader waits behind the writer")
			}
			select {
			case <-wrote:
				t.Fatal("a writer got in while NewDiff runs")
			default:
			}
		}
		if i >= len(recs) {
			return errStopTest
		}
		*rec = recs[i]
		i++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-wrote
}
