package volumes

import (
	"errors"
	"testing"
	"time"
)

func TestQueryTimeout(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	q := &querier{timeout: 100 * time.Millisecond, stat: func(v Volume) (Volume, error) {
		switch v.Path {
		case "hang":
			<-block // a hard NFS mount
		case "fail":
			return v, errors.New("access denied")
		case "empty":
			return v, errSkip
		}
		v.Total, v.Free = 100, 40
		return v, nil
	}}
	vols := []Volume{{Path: "ok"}, {Path: "hang", Network: true}, {Path: "fail"}, {Path: "empty"}, {Path: "ok2"}}

	start := time.Now()
	got := q.query(vols)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("query took %v", d)
	}
	if len(got) != 4 {
		t.Fatalf("got %d volumes, want 4 (empty skipped): %+v", len(got), got)
	}
	if v := got[0]; !v.Available || v.Total != 100 || v.Reason != "" {
		t.Errorf("ok = %+v", v)
	}
	if v := got[1]; v.Available || !v.Network || v.Reason != "not responding" {
		t.Errorf("hang = %+v", v)
	}
	if v := got[2]; v.Available || v.Reason != "access denied" {
		t.Errorf("fail = %+v", v)
	}
	if v := got[3]; !v.Available || v.Path != "ok2" {
		t.Errorf("ok2 = %+v", v)
	}

	// The stuck call is reused rather than started again.
	q.query(vols[1:2])
	q.mu.Lock()
	n := len(q.inflight)
	q.mu.Unlock()
	if n != 1 {
		t.Errorf("%d calls in flight, want 1", n)
	}
}

func TestList(t *testing.T) {
	vols := List()
	if len(vols) == 0 {
		t.Fatal("no volumes")
	}
	for _, v := range vols {
		if v.Path == "" {
			t.Errorf("volume without path: %+v", v)
		}
	}
}
