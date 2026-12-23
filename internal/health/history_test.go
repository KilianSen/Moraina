package health

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const tb = 1_000_000_000_000

func TestHistoryAppendReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), HistoryFileName)
	h, err := OpenHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	for i := range 3 {
		err := h.Append(now.Add(time.Duration(i)*6*time.Hour), map[string]Sample{
			"dA": {Written: new(int64(10*tb + i*tb)), PercentUsed: new(5)},
			"dB": {},                     // empty: left out
			"":   {Temperature: new(30)}, // no ID: left out
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "\n"); n != 3 || strings.Contains(string(data), "dB") {
		t.Fatalf("file:\n%s", data)
	}
	if err := os.WriteFile(path, append(data, []byte("garbage\n{\"t\":5,\"d\":[{\"id\":\"dA\"}]}\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := OpenHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	got := r.Get("dA", 0, 0)
	if len(got) != 3 || *got[2].Written != 12*tb || got[0].T != now.Unix() {
		t.Fatalf("reloaded %+v", got)
	}
	if last, ok := r.Last("dA"); !ok || last.T != now.Add(12*time.Hour).Unix() {
		t.Errorf("Last = %+v", last)
	}
	if r.Due("dA", now.Add(13*time.Hour), 6*time.Hour) || !r.Due("dA", now.Add(18*time.Hour), 6*time.Hour) || !r.Due("dX", now, time.Hour) {
		t.Error("Due")
	}
	if thin := r.Get("dA", 0, 2); len(thin) != 2 || thin[1].T != got[2].T {
		t.Errorf("thinned %+v", thin)
	}
}

func TestHistoryCompaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), HistoryFileName)
	h, _ := OpenHistory(path)
	now := time.Unix(1_900_000_000, 0)
	start := now.Add(-6 * 366 * 24 * time.Hour)
	// Every 6 hours for six years.
	for at := start; !at.After(now); at = at.Add(6 * time.Hour) {
		h.series["dA"] = append(h.series["dA"], Sample{T: at.Unix(), PercentUsed: new(1)})
	}
	if err := h.Compact(now); err != nil {
		t.Fatal(err)
	}
	got := h.Get("dA", 0, 0)
	oldest := now.Add(-Retention.All).Unix()
	if got[0].T < oldest {
		t.Errorf("kept a sample older than the retention: %v", time.Unix(got[0].T, 0))
	}
	// Up to 90 days all of them (4 a day: one per hour bucket at most),
	// then one a day up to five years.
	if n := len(got); n < 2050 || n > 2150 {
		t.Errorf("%d samples after compaction", n)
	}
	r, _ := OpenHistory(path)
	if len(r.Get("dA", 0, 0)) != len(got) {
		t.Error("the file does not match memory")
	}
}

func TestSummarize(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	day := int64(86400)
	list := make([]Sample, 0, 201)
	// 200 days: 50 GB written a day, 1% wear every 20 days from 10%.
	for d := range int64(201) {
		list = append(list, Sample{
			T:           now.Unix() - (200-d)*day,
			Written:     new(d * 50_000_000_000),
			PercentUsed: new(10 + int(d/20)),
			Pending:     new(int64(0)),
		})
	}
	s := summarize(list, now)
	if s.Samples != 201 || s.Since != list[0].T {
		t.Errorf("counts %+v", s)
	}
	if s.WriteRate == nil || *s.WriteRate != 50_000_000_000 {
		t.Errorf("write rate %v", s.WriteRate)
	}
	// 10 points in 200 days: 18.25% a year; 80 points left: 1600 days.
	if s.WearRate == nil || *s.WearRate < 18 || *s.WearRate > 18.5 {
		t.Errorf("wear rate %v", s.WearRate)
	}
	if s.DaysLeft == nil || *s.DaysLeft < 1590 || *s.DaysLeft > 1610 {
		t.Errorf("days left %v", s.DaysLeft)
	}
	if s.Baseline == nil || s.Baseline.T != now.Unix()-30*day {
		t.Errorf("baseline %+v", s.Baseline)
	}

	// Too short a history: no rates.
	short := summarize(list[195:], now)
	if short.WearRate != nil || short.DaysLeft != nil || short.WriteRate == nil {
		t.Errorf("five days: %+v", short)
	}
	// One sample: nothing.
	if one := summarize(list[200:], now); one.WriteRate != nil || one.DaysLeft != nil {
		t.Errorf("one sample: %+v", one)
	}
	// Worn out: no days left.
	worn := summarize([]Sample{{T: now.Unix(), PercentUsed: new(101)}}, now)
	if worn.DaysLeft == nil || *worn.DaysLeft != 0 {
		t.Errorf("worn out: %+v", worn.DaysLeft)
	}
	if empty := summarize(nil, now); empty.Samples != 0 || empty.Baseline != nil {
		t.Errorf("empty: %+v", empty)
	}
}

func TestSampleOf(t *testing.T) {
	h := Health{DataWritten: new(int64(5)), PercentUsed: new(7), Temperature: new(33), Pending: new(int64(1))}
	s := SampleOf(&h, time.Unix(100, 0))
	if s.T != 100 || *s.Written != 5 || *s.PercentUsed != 7 || *s.Temperature != 33 || *s.Pending != 1 || s.Reallocated != nil {
		t.Errorf("%+v", s)
	}
}
