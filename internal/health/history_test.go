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
		h.series["dA"] = append(h.series["dA"], Sample{T: at.Unix(), PercentUsed: new(1), Temperature: new(30 + at.UTC().Hour()/6)})
	}
	if err := h.Compact(now); err != nil {
		t.Fatal(err)
	}
	got := h.Get("dA", 0, 0)
	oldest := now.Add(-KeepAll).Unix()
	if got[0].T < oldest {
		t.Errorf("kept a sample older than the retention: %v", time.Unix(got[0].T, 0))
	}
	// Up to 30 days all of them (4 a day), then one a day up to five years.
	if n := len(got); n < 1900 || n > 2000 {
		t.Errorf("%d samples after compaction", n)
	}
	// A merged day keeps its last temperature and its range. The oldest
	// kept day is cut by the retention, so look at the one after it.
	if d := got[1]; d.TempMin == nil || d.TempMax == nil || *d.TempMin > *d.Temperature || *d.TempMax < *d.Temperature || *d.TempMax-*d.TempMin != 3 {
		t.Errorf("merged day %+v", d)
	}
	if last := got[len(got)-1]; last.TempMin != nil || last.T != now.Unix() {
		t.Errorf("a recent sample was changed: %+v", last)
	}
	// Compacting again changes nothing.
	if err := h.Compact(now); err != nil || len(h.Get("dA", 0, 0)) != len(got) {
		t.Errorf("second compaction: %v, %d samples", err, len(h.Get("dA", 0, 0)))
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
	// 10 points in 200 days: 18.25% a year; 80 points left: 1600 days
	// (the robust estimate over the last 12 weeks, within its steps).
	if s.WearRate == nil || *s.WearRate < 17 || *s.WearRate > 19.5 {
		t.Errorf("wear rate %v", s.WearRate)
	}
	if s.DaysLeft == nil || *s.DaysLeft < 1500 || *s.DaysLeft > 1750 {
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
	h := Health{
		DataWritten: new(int64(5)), DataRead: new(int64(6)), PercentUsed: new(7), Temperature: new(33), Pending: new(int64(1)),
		AvailableSpare: new(100), MediaErrors: new(int64(2)), UnsafeShutdowns: new(int64(9)), CRCErrors: new(int64(3)),
		Uncorrectable: new(int64(4)), ReportedUncorrectable: new(int64(8)),
	}
	s := SampleOf(&h, time.Unix(100, 0))
	if s.T != 100 || *s.Written != 5 || *s.Read != 6 || *s.PercentUsed != 7 || *s.Temperature != 33 || *s.Pending != 1 || s.Reallocated != nil ||
		*s.Spare != 100 || *s.MediaErrors != 2 || *s.UnsafeShutdowns != 9 || *s.CRCErrors != 3 || *s.Uncorrectable != 4 || *s.Reported != 8 {
		t.Errorf("%+v", s)
	}
	if (Sample{UnsafeShutdowns: new(int64(0))}).empty() || !(Sample{T: 5}).empty() {
		t.Error("empty")
	}
}

func TestMergeSamples(t *testing.T) {
	a := Sample{T: 1, Temperature: new(40), Pending: new(int64(1)), Written: new(int64(10))}
	b := Sample{T: 2, Temperature: new(35), Written: new(int64(20))}
	m := mergeSamples(a, b)
	if m.T != 2 || *m.Temperature != 35 || *m.TempMin != 35 || *m.TempMax != 40 || *m.Pending != 1 || *m.Written != 20 {
		t.Errorf("merged %+v", m)
	}
	c := mergeSamples(m, Sample{T: 3, Temperature: new(50)})
	if *c.TempMin != 35 || *c.TempMax != 50 || *c.Temperature != 50 {
		t.Errorf("merged again %+v", c)
	}
	// One temperature: no range.
	if one := mergeSamples(Sample{T: 1, Temperature: new(30)}, Sample{T: 2, Pending: new(int64(0))}); one.TempMin != nil || *one.Temperature != 30 {
		t.Errorf("one temperature %+v", one)
	}
}

func TestThinMerge(t *testing.T) {
	list := make([]Sample, 0, 100)
	for i := range 100 {
		list = append(list, Sample{T: int64(i) * 3600, Temperature: new(30 + i%10)})
	}
	got := thinMerge(list, 10)
	if len(got) > 10 || len(got) < 8 || got[len(got)-1].T != list[99].T {
		t.Fatalf("thinned to %d, last %d", len(got), got[len(got)-1].T)
	}
	if *got[0].TempMin != 30 || *got[0].TempMax != 39 {
		t.Errorf("range lost: %+v", got[0])
	}
	if len(thinMerge(list, 0)) != 100 || len(thinMerge(list[:5], 10)) != 5 {
		t.Error("no thinning")
	}
}

// A sample stamped more than a day ahead (a clock that was wrong) does not
// hold recording up; one within the interval does.
func TestHistoryDueIgnoresFuture(t *testing.T) {
	h, err := OpenHistory("")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	if !h.Due("d", now, time.Hour) {
		t.Error("no samples: not due")
	}
	if err := h.Append(now.Add(30*24*time.Hour), map[string]Sample{"d": {Temperature: new(30)}}); err != nil {
		t.Fatal(err)
	}
	if !h.Due("d", now, time.Hour) {
		t.Error("a sample a month ahead holds recording up")
	}
	if err := h.Append(now.Add(-10*time.Minute), map[string]Sample{"d": {Temperature: new(31)}}); err != nil {
		t.Fatal(err)
	}
	if h.Due("d", now, time.Hour) {
		t.Error("due 10 minutes after a sample")
	}
	if !h.Due("d", now.Add(time.Hour), time.Hour) {
		t.Error("not due an hour later")
	}
}
