package health

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/history"
)

// The health history: a few numbers per drive, taken every few hours, in
// a JSON Lines file beside the free space history (health.jsonl), one line
// per round: {"t":…,"d":[{"id":"d…","w":…,"u":…},…]}. Drives are keyed by
// their ID (a hash: the serial number is never written). Samples are kept
// as taken for 30 days, then merged into one a day (the day's last values,
// and its lowest and highest temperature), and dropped after five years:
// wear is slow. Rounds are appended; compaction rewrites the file
// atomically, once a day.

// HistoryFileName is the name of the health history in the config folder.
const HistoryFileName = "health.jsonl"

// HistoryPath returns where the health history is stored.
func HistoryPath() (string, error) {
	return configdir.File(HistoryFileName)
}

// Retention of the health history: samples younger than KeepFull are kept
// as taken, older ones one a day, up to KeepAll.
const (
	KeepFull = 30 * 24 * time.Hour
	KeepAll  = 5 * 366 * 24 * time.Hour
)

const (
	compactEvery = 24 * time.Hour
	maxDevices   = 64
	daySeconds   = 86400
)

// Sample is one reading of a drive's health. Fields the drive did not
// give are nil.
//
// A sample older than KeepFull stands for a whole day (UTC): its values are
// the day's last, TempMin and TempMax the day's lowest and highest
// temperature (left out when the day had a single one).
type Sample struct {
	// T is when it was taken, in Unix seconds.
	T int64 `json:"t"`
	// Written and Read are the host's writes and reads, in bytes.
	Written *int64 `json:"w,omitempty"`
	Read    *int64 `json:"rd,omitempty"`
	// PercentUsed is the endurance used (NVMe Percentage Used, or 100
	// minus an ATA SSD's wear attribute: see Health.PercentUsed).
	PercentUsed  *int   `json:"u,omitempty"`
	PowerOnHours *int64 `json:"h,omitempty"`
	// Temperature in °C; TempMin and TempMax see above.
	Temperature *int `json:"c,omitempty"`
	TempMin     *int `json:"cn,omitempty"`
	TempMax     *int `json:"cx,omitempty"`
	// Spare is the NVMe available spare, percent.
	Spare *int `json:"s,omitempty"`
	// The error counters: SMART 5, 197, 198, 199, 187 and NVMe media
	// errors; unsafe shutdowns (NVMe).
	Pending         *int64 `json:"p,omitempty"`
	Reallocated     *int64 `json:"r,omitempty"`
	Uncorrectable   *int64 `json:"x,omitempty"`
	CRCErrors       *int64 `json:"crc,omitempty"`
	Reported        *int64 `json:"ru,omitempty"`
	MediaErrors     *int64 `json:"m,omitempty"`
	UnsafeShutdowns *int64 `json:"us,omitempty"`
}

// SampleOf takes the sample of h at now.
func SampleOf(h *Health, now time.Time) Sample {
	return Sample{
		T: now.Unix(), Written: h.DataWritten, Read: h.DataRead, PercentUsed: h.PercentUsed, PowerOnHours: h.PowerOnHours,
		Temperature: h.Temperature, Spare: h.AvailableSpare, Pending: h.Pending, Reallocated: h.Reallocated,
		Uncorrectable: h.Uncorrectable, CRCErrors: h.CRCErrors, Reported: h.ReportedUncorrectable,
		MediaErrors: h.MediaErrors, UnsafeShutdowns: h.UnsafeShutdowns,
	}
}

// empty reports whether the sample holds no reading.
func (s Sample) empty() bool {
	return s.Written == nil && s.Read == nil && s.PercentUsed == nil && s.PowerOnHours == nil &&
		s.Temperature == nil && s.Spare == nil && s.Pending == nil && s.Reallocated == nil &&
		s.Uncorrectable == nil && s.CRCErrors == nil && s.Reported == nil && s.MediaErrors == nil &&
		s.UnsafeShutdowns == nil
}

// later returns b's value if it has one, else a's.
func later[T any](a, b *T) *T {
	if b != nil {
		return b
	}
	return a
}

// tempRange returns the lowest and highest temperature of s, nil if none.
func (s Sample) tempRange() (lo, hi *int) {
	lo, hi = later(s.Temperature, s.TempMin), later(s.Temperature, s.TempMax)
	return lo, hi
}

// mergeSamples folds the later sample b into a: b's time, each value the latest
// known, the temperature range of both.
func mergeSamples(a, b Sample) Sample {
	alo, ahi := a.tempRange()
	blo, bhi := b.tempRange()
	out := Sample{
		T: b.T, Written: later(a.Written, b.Written), Read: later(a.Read, b.Read),
		PercentUsed: later(a.PercentUsed, b.PercentUsed), PowerOnHours: later(a.PowerOnHours, b.PowerOnHours),
		Temperature: later(a.Temperature, b.Temperature), Spare: later(a.Spare, b.Spare),
		Pending: later(a.Pending, b.Pending), Reallocated: later(a.Reallocated, b.Reallocated),
		Uncorrectable: later(a.Uncorrectable, b.Uncorrectable), CRCErrors: later(a.CRCErrors, b.CRCErrors),
		Reported: later(a.Reported, b.Reported), MediaErrors: later(a.MediaErrors, b.MediaErrors),
		UnsafeShutdowns: later(a.UnsafeShutdowns, b.UnsafeShutdowns),
	}
	out.TempMin = extreme(alo, blo, false)
	out.TempMax = extreme(ahi, bhi, true)
	if out.TempMin != nil && out.TempMax != nil && out.Temperature != nil &&
		*out.TempMin == *out.Temperature && *out.TempMax == *out.Temperature {
		out.TempMin, out.TempMax = nil, nil
	}
	return out
}

// extreme returns the higher (max) or lower of two optional values.
func extreme(a, b *int, high bool) *int {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case (*b > *a) == high && *b != *a:
		return b
	}
	return a
}

// downsample keeps the samples younger than KeepFull as they are, merges
// older ones into one per day (UTC) and drops those older than KeepAll or
// more than a day in the future (a clock that was wrong).
func downsample(list []Sample, now time.Time) []Sample {
	n := now.Unix()
	full := n - int64(KeepFull/time.Second)
	oldest := n - int64(KeepAll/time.Second)
	out := make([]Sample, 0, len(list))
	for i := 0; i < len(list); {
		smp := list[i]
		i++
		if smp.T < oldest || smp.T > n+daySeconds {
			continue
		}
		if smp.T >= full {
			out = append(out, smp)
			continue
		}
		day := floorDiv(smp.T, daySeconds)
		for i < len(list) && list[i].T < full && floorDiv(list[i].T, daySeconds) == day {
			smp = mergeSamples(smp, list[i])
			i++
		}
		out = append(out, smp)
	}
	return out
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// thinMerge merges list into at most maxPoints samples over equal spans of
// time (0 for all), so that a thinned series keeps each span's last values
// and its temperature range.
func thinMerge(list []Sample, maxPoints int) []Sample {
	if maxPoints <= 0 || len(list) <= maxPoints {
		return list
	}
	t0, t1 := list[0].T, list[len(list)-1].T
	width := max((t1-t0)/int64(maxPoints)+1, 1)
	out := make([]Sample, 0, maxPoints)
	for i := 0; i < len(list); {
		smp := list[i]
		b := (smp.T - t0) / width
		for i++; i < len(list) && (list[i].T-t0)/width == b; i++ {
			smp = mergeSamples(smp, list[i])
		}
		out = append(out, smp)
	}
	return out
}

type entry struct {
	ID string `json:"id"`
	Sample
}

type line struct {
	T int64   `json:"t"`
	D []entry `json:"d"`
}

// History holds the health samples of every drive, in memory and in its
// file. It is safe for concurrent use.
type History struct {
	mu        sync.Mutex
	path      string
	series    map[string][]Sample
	compacted time.Time
}

// OpenHistory loads the health history at path ("" keeps it in memory
// only). A missing file is an empty history; unreadable lines are skipped.
func OpenHistory(path string) (*History, error) {
	s := &History{path: path, series: map[string][]Sample{}}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // our own file in the config folder
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s, nil
	case err != nil:
		return s, err
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var l line
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.T <= 0 {
			continue
		}
		for i := range l.D[:min(len(l.D), maxDevices)] {
			e := &l.D[i]
			if e.ID == "" || e.empty() {
				continue
			}
			e.T = l.T
			s.series[e.ID] = append(s.series[e.ID], e.Sample)
		}
	}
	for id, list := range s.series {
		sort.SliceStable(list, func(i, j int) bool { return list[i].T < list[j].T })
		s.series[id] = list
	}
	return s, nil
}

// Last returns the newest sample of the drive, false if there is none.
func (s *History) Last(id string) (Sample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.series[id]
	if len(list) == 0 {
		return Sample{}, false
	}
	return list[len(list)-1], true
}

// Due reports whether the drive was last sampled at least every ago.
// Samples stamped more than a day after now (by a clock that was wrong;
// dropped at the next compaction) are not counted, so they do not hold
// recording up.
func (s *History) Due(id string, now time.Time, every time.Duration) bool {
	limit := now.Unix() + daySeconds
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.series[id]
	for i := range slices.Backward(list) {
		if t := list[i].T; t <= limit {
			return now.Sub(time.Unix(t, 0)) >= every
		}
	}
	return true
}

// Append records samples of several drives (by ID) taken at now. Empty
// samples are left out.
func (s *History) Append(now time.Time, samples map[string]Sample) error {
	t := now.Unix()
	round := make([]entry, 0, len(samples))
	for id := range samples {
		smp := samples[id]
		if id == "" || smp.empty() {
			continue
		}
		smp.T = t
		round = append(round, entry{ID: id, Sample: smp})
	}
	if len(round) == 0 {
		return nil
	}
	slices.SortFunc(round, func(a, b entry) int { return cmp.Compare(a.ID, b.ID) })
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range round {
		e := &round[k]
		list := s.series[e.ID]
		i := sort.Search(len(list), func(i int) bool { return list[i].T > t })
		s.series[e.ID] = slices.Insert(list, i, e.Sample)
	}
	if s.path == "" {
		return nil
	}
	if now.Sub(s.compacted) >= compactEvery {
		return s.compactLocked(now)
	}
	data, err := json.Marshal(line{T: t, D: round})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(data, '\n'))
	return errors.Join(werr, f.Close())
}

// Compact thins out and prunes the history as of now and rewrites the file.
func (s *History) Compact(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.compactLocked(now)
}

func (s *History) compactLocked(now time.Time) error {
	rounds := map[int64][]entry{}
	for id, list := range s.series {
		list = downsample(list, now)
		if len(list) == 0 {
			delete(s.series, id)
			continue
		}
		s.series[id] = list
		for k := range list {
			rounds[list[k].T] = append(rounds[list[k].T], entry{ID: id, Sample: list[k]})
		}
	}
	s.compacted = now
	if s.path == "" {
		return nil
	}
	times := make([]int64, 0, len(rounds))
	for t := range rounds {
		times = append(times, t)
	}
	slices.Sort(times)
	var buf bytes.Buffer
	for _, t := range times {
		r := rounds[t]
		slices.SortFunc(r, func(a, b entry) int { return cmp.Compare(a.ID, b.ID) })
		data, err := json.Marshal(line{T: t, D: r})
		if err != nil {
			return err
		}
		buf.Write(append(data, '\n'))
	}
	return history.WriteAtomic(s.path, buf.Bytes())
}

// Get returns the drive's samples at or after since (Unix seconds), at
// most maxPoints (0 for all), evenly thinned keeping the newest.
func (s *History) Get(id string, since int64, maxPoints int) []Sample {
	s.mu.Lock()
	list := s.series[id]
	i := sort.Search(len(list), func(i int) bool { return list[i].T >= since })
	list = slices.Clone(list[i:])
	s.mu.Unlock()
	if maxPoints <= 0 || len(list) <= maxPoints {
		if list == nil {
			return []Sample{}
		}
		return list
	}
	if maxPoints == 1 {
		return list[len(list)-1:]
	}
	out := make([]Sample, 0, maxPoints)
	last := len(list) - 1
	for i := range maxPoints {
		out = append(out, list[i*last/(maxPoints-1)])
	}
	return out
}

// Summary is what the history says about a drive.
type Summary struct {
	// Samples is how many samples there are; Since when the first was taken
	// (Unix seconds, 0 if none).
	Samples int   `json:"samples"`
	Since   int64 `json:"since"`
	// WriteRate is the data written per day over the last 30 days (or as
	// far back as the history goes, at least a day), nil if unknown.
	WriteRate *int64 `json:"writeRate"`
	// WearRate is the endurance used per year, in percent, nil if the
	// history does not show any wear yet (the drive counts whole
	// percents: it takes a while).
	WearRate *float64 `json:"wearRate"`
	// DaysLeft is a rough estimate of the days until the rated endurance
	// is used up (100%) at the current wear rate, nil if unknown; 0 when
	// it already is.
	DaysLeft *int `json:"daysLeft"`
	// Baseline is the oldest sample of the last 30 days, the one changes
	// are measured against; nil if there is none.
	Baseline *Sample `json:"baseline"`
}

// Window over which write rates and changes are measured.
const rateWindow = 30 * 24 * time.Hour

// minWearSpan is how long the history must span before a wear rate is
// estimated from it.
const minWearSpan = 14 * 24 * time.Hour

// Summarize computes the write rate and the life estimate of a drive from
// its history as of now.
func (s *History) Summarize(id string, now time.Time) Summary {
	return summarize(s.Get(id, 0, 0), now)
}

func summarize(list []Sample, now time.Time) Summary {
	var sum Summary
	sum.Samples = len(list)
	if len(list) == 0 {
		return sum
	}
	sum.Since = list[0].T
	last := list[len(list)-1]
	from := now.Add(-rateWindow).Unix()
	i := sort.Search(len(list), func(i int) bool { return list[i].T >= from })
	if i < len(list) {
		b := list[i]
		sum.Baseline = &b
	}
	// Write rate: the first sample in the window with a value against the
	// newest.
	if last.Written != nil {
		for k := range list[i:] {
			smp := &list[i+k]
			if smp.Written == nil {
				continue
			}
			days := float64(last.T-smp.T) / 86400
			if days >= 1 && *last.Written >= *smp.Written {
				sum.WriteRate = new(int64(float64(*last.Written-*smp.Written) / days))
			}
			break
		}
	}
	// Wear rate: the whole history, since wear moves in whole percents.
	if last.PercentUsed != nil {
		u := *last.PercentUsed
		if u >= wearOut {
			sum.DaysLeft = new(0)
		}
		for k := range list {
			smp := &list[k]
			if smp.PercentUsed == nil {
				continue
			}
			span := time.Duration(last.T-smp.T) * time.Second
			if span >= minWearSpan && u > *smp.PercentUsed {
				perDay := float64(u-*smp.PercentUsed) / span.Hours() * 24
				sum.WearRate = new(perDay * 365)
				if u < wearOut {
					days := float64(wearOut-u) / perDay
					sum.DaysLeft = new(int(math.Min(days, 100*365)))
				}
			}
			break
		}
	}
	robustWear(&sum, list)
	return sum
}

// robustWear replaces the end-to-end wear estimate with the robust one
// (see ForecastWear) where the history is long enough for both, so that
// the advice and the trends tell the same.
func robustWear(sum *Summary, list []Sample) {
	if sum.WearRate == nil {
		return
	}
	if f := ForecastWear(list); f.Available && f.To100 != nil {
		sum.WearRate = new(f.RatePerDay * 365)
		sum.DaysLeft = new(f.To100.Days)
	}
}
