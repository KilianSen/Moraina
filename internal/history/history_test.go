package history

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const gb = 1_000_000_000

func TestAppendAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	// The first Append compacts (rewrites); the next ones append.
	for i := range 3 {
		err := s.Append(now.Add(time.Duration(i)*15*time.Minute), []Reading{
			{Path: `C:\`, Total: 100 * gb, Free: int64(50-i) * gb},
			{Path: `D:\`, Total: 0, Free: 0}, // no size: left out
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "\n"); n != 3 {
		t.Fatalf("file has %d lines, want 3:\n%s", n, data)
	}
	// A broken line is skipped.
	if err := os.WriteFile(path, append(data, []byte("{not json\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := r.Get(`C:\`, 0, 0)
	if len(got) != 3 || got[2].Free != 48*gb || got[0].T != now.Unix() {
		t.Fatalf("reloaded %+v", got)
	}
	if len(r.Get(`D:\`, 0, 0)) != 0 {
		t.Fatal("a volume without a size was recorded")
	}
	if all := r.All(now.Unix()+1, 0); len(all) != 1 || len(all[0].Samples) != 2 {
		t.Fatalf("All since the second sample: %+v", all)
	}
	if !r.Last().Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("Last = %v", r.Last())
	}
}

func TestDownsample(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var list []Sample
	// Every 15 minutes for 400 days.
	for at := now.Add(-400 * 24 * time.Hour); !at.After(now); at = at.Add(15 * time.Minute) {
		list = append(list, Sample{T: at.Unix(), Total: 100, Free: 50})
	}
	got := Downsample(list, now)
	full, hourly, daily := 0, 0, 0
	for i, s := range got {
		age := now.Sub(time.Unix(s.T, 0))
		switch {
		case age > KeepAll:
			t.Fatalf("kept a sample %v old", age)
		case age < KeepFull:
			full++
		case age < KeepHourly:
			hourly++
		default:
			daily++
		}
		if i > 0 && got[i-1].T >= s.T {
			t.Fatal("not sorted")
		}
	}
	// 7 days at 4 an hour, 83 days at one an hour, 276 days at one a day
	// (give or take the samples at the band edges).
	if full < 7*24*4-1 || full > 7*24*4+1 {
		t.Errorf("full resolution: %d", full)
	}
	if hourly < 83*24-2 || hourly > 83*24+2 {
		t.Errorf("hourly: %d", hourly)
	}
	if daily < 274 || daily > 278 {
		t.Errorf("daily: %d", daily)
	}
	// Compacting again changes nothing.
	if again := Downsample(got, now); len(again) != len(got) {
		t.Errorf("not idempotent: %d then %d", len(got), len(again))
	}
}

func TestCompactRewrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	s, _ := Open(path)
	old := time.Unix(1_700_000_000, 0)
	if err := s.Append(old, []Reading{{Path: "/", Total: 10, Free: 5}}); err != nil {
		t.Fatal(err)
	}
	now := old.Add(400 * 24 * time.Hour)
	if err := s.Append(now, []Reading{{Path: "/", Total: 10, Free: 4}}); err != nil {
		t.Fatal(err)
	}
	r, _ := Open(path)
	if got := r.Get("/", 0, 0); len(got) != 1 || got[0].Free != 4 {
		t.Fatalf("after compacting: %+v", got)
	}
}

func TestThin(t *testing.T) {
	list := make([]Sample, 0, 100)
	for i := range 100 {
		list = append(list, Sample{T: int64(i + 1)})
	}
	got := thin(list, 10)
	if len(got) != 10 || got[0].T != 1 || got[9].T != 100 {
		t.Fatalf("thin: %+v", got)
	}
	if thin(nil, 5) == nil {
		t.Fatal("nil instead of an empty list")
	}
}

func TestThresholdLimit(t *testing.T) {
	cases := []struct {
		th    Threshold
		total int64
		want  int64
	}{
		{Threshold{Percent: 10, GB: 10}, 64 * gb, 6_400_000_000},
		{Threshold{Percent: 10, GB: 10}, 4000 * gb, 10 * gb},
		{Threshold{Percent: 10}, 4000 * gb, 400 * gb},
		{Threshold{Percent: 10, GB: 10, Off: true}, 64 * gb, 0},
		{Threshold{Percent: 0, GB: 10}, 64 * gb, 0},
	}
	for _, c := range cases {
		if got := c.th.Limit(c.total); got != c.want {
			t.Errorf("%+v.Limit(%d) = %d, want %d", c.th, c.total, got, c.want)
		}
	}
}

func TestAlertsRateLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), AlertsFileName)
	a := OpenAlerts(path)
	th := Threshold{Percent: 10, GB: 10}
	total := int64(1000 * gb) // limit: 10 GB, step 2.5 GB
	now := time.Unix(1_800_000_000, 0)
	steps := []struct {
		after time.Duration
		free  int64
		want  bool
	}{
		{0, 20 * gb, false},                    // not low
		{time.Minute, 9 * gb, true},            // low: first alert
		{2 * time.Minute, 8 * gb, false},       // dropped by less than a step
		{3 * time.Minute, 6 * gb, true},        // dropped by a step
		{4 * time.Hour, 6 * gb, false},         // same day
		{28 * time.Hour, 6 * gb, true},         // a day later
		{29 * time.Hour, 11 * gb, false},       // recovered
		{30 * time.Hour, 9 * gb, true},         // low again after recovering
		{31 * time.Hour, 9 * gb, false},        // still low, same day
		{60 * time.Hour, 9 * gb, true},         // and the next day
		{61 * time.Hour, 6_400_000_000, true},  // a step below the last alert
		{62 * time.Hour, 6_300_000_000, false}, // not another step
	}
	for i, s := range steps {
		if got := a.Check(`C:\`, total, s.free, th, now.Add(s.after)); got != s.want {
			t.Fatalf("step %d (%v, %d free): alert %v, want %v", i, s.after, s.free, got, s.want)
		}
	}
	// The state survives a restart.
	b := OpenAlerts(path)
	if b.Check(`C:\`, total, 6_300_000_000, th, now.Add(63*time.Hour)) {
		t.Fatal("alerted again after reopening")
	}
	if !b.Check(`D:\`, total, gb, th, now) {
		t.Fatal("another drive was not alerted about")
	}
	// Another process on the same file does not repeat an alert.
	if a.Check(`D:\`, total, gb, th, now.Add(time.Minute)) {
		t.Fatal("the other process alerted again")
	}
}

// Two Moraina processes on one history file (a normal one and one running
// as administrator): compacting keeps the samples the other appended.
func TestTwoStoresOnOneFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-time.Hour).Truncate(time.Second)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	r := func(free int64) []Reading { return []Reading{{Path: "C:\\", Total: 1000, Free: free}} }
	// The first append of each compacts.
	if err := a.Append(at(0), r(500)); err != nil {
		t.Fatal(err)
	}
	if err := b.Append(at(15), r(490)); err != nil {
		t.Fatal(err)
	}
	if err := a.Append(at(30), r(480)); err != nil {
		t.Fatal(err)
	}
	if err := b.Compact(at(45)); err != nil {
		t.Fatal(err)
	}
	c, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := c.All(0, 0)
	if len(got) != 1 || len(got[0].Samples) != 3 {
		t.Fatalf("history = %+v, want the three samples of both", got)
	}
}
