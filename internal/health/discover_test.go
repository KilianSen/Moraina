package health

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"moraina/internal/drive"
)

func TestDiscover(t *testing.T) {
	devs := map[string]string{"/": "/dev/nvme0n1", "/home": "/dev/nvme0n1", "/data": "/dev/sda", "/net": "", "/snap/x": "/dev/loop3"}
	of := func(p string) (drive.Info, error) {
		if p == "/broken" {
			return drive.Info{}, errors.New("no")
		}
		return drive.Info{Device: devs[p], Kind: drive.KindSSD}, nil
	}
	got := discover([]string{"/", "/data", "/home", "/net", "/broken", "/home", "/snap/x"}, of)
	if len(got) != 2 || got[0].Path != "/dev/nvme0n1" || len(got[0].Volumes) != 2 || got[0].Volumes[1] != "/home" ||
		got[1].Path != "/dev/sda" || got[1].Info.Kind != drive.KindSSD {
		t.Errorf("got %+v", got)
	}
}

// A lookup that hangs is given up on after the timeout, and its path is
// skipped at once until it returns; other paths are looked up meanwhile.
func TestLookupsGuard(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	l := &Lookups{timeout: 50 * time.Millisecond, of: func(p string) (drive.Info, error) {
		if p == "/stuck" {
			calls.Add(1)
			<-release
		}
		return drive.Info{Device: "/dev/" + p[1:]}, nil
	}}
	if _, err := l.Of("/stuck"); !errors.Is(err, errLookupStuck) {
		t.Fatalf("stuck lookup: %v", err)
	}
	start := time.Now()
	if _, err := l.Of("/stuck"); !errors.Is(err, errLookupStuck) || time.Since(start) > 40*time.Millisecond {
		t.Fatalf("stuck path asked again: %v after %v", err, time.Since(start))
	}
	if got := discover([]string{"/stuck", "/ok"}, l.Of); len(got) != 1 || got[0].Path != "/dev/ok" {
		t.Errorf("discover with a stuck path: %+v", got)
	}
	if calls.Load() != 1 {
		t.Errorf("%d lookups of the stuck path, want 1", calls.Load())
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := l.Of("/stuck")
		if err == nil {
			if info.Device != "/dev/stuck" || calls.Load() != 2 {
				t.Errorf("after release: %+v, %d calls", info, calls.Load())
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the path stayed skipped after its lookup returned")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
