// Package history keeps how full each drive was over time: a sample of
// every volume's total and free space, taken every few minutes while
// Moraina runs. Samples are appended to a JSON Lines file in the config
// folder (history.jsonl), one line per round of samples, and the file is
// compacted now and then: recent samples are kept as taken, older ones are
// thinned out to one an hour, then one a day, and samples older than a
// year are dropped. A year of 15-minute samples of ten drives stays under
// a megabyte.
package history

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/fsutil"
)

// FileName is the name of the history file in the config folder.
const FileName = "history.jsonl"

// DefaultPath returns where the history is stored (see configdir.Dir).
func DefaultPath() (string, error) {
	return configdir.File(FileName)
}

// Sample is one reading of a volume.
type Sample struct {
	// T is when it was taken, in Unix seconds.
	T     int64 `json:"t"`
	Total int64 `json:"total"`
	Free  int64 `json:"free"`
}

// Reading is the state of one volume in a round of samples.
type Reading struct {
	Path  string
	Total int64
	Free  int64
}

// Series is the history of one volume.
type Series struct {
	Path    string   `json:"path"`
	Samples []Sample `json:"samples"`
}

// Retention: how long samples are kept at which resolution.
const (
	// KeepFull: samples younger than this are kept as taken.
	KeepFull = 7 * 24 * time.Hour
	// KeepHourly: up to this age one sample an hour is kept, then one a day.
	KeepHourly = 90 * 24 * time.Hour
	// KeepAll: older samples are dropped.
	KeepAll = 366 * 24 * time.Hour
	// compactEvery is how often Append rewrites the file.
	compactEvery = 24 * time.Hour
	// maxVolumes caps how many volumes one line records, against a
	// corrupt file growing the memory without bound.
	maxVolumes = 256
)

// line is one round of samples in the file: {"t":…,"d":[["C:\\",total,free],…]}.
type line struct {
	T int64             `json:"t"`
	D []json.RawMessage `json:"d"`
}

// Store holds the history in memory and in its file. It is safe for
// concurrent use.
type Store struct {
	mu        sync.Mutex
	path      string // "" keeps the history in memory only
	series    map[string][]Sample
	compacted time.Time
}

// Open loads the history at path. A missing file is an empty history;
// lines that cannot be read are skipped. An empty path keeps the history in
// memory only.
func Open(path string) (*Store, error) {
	s := &Store{path: path, series: map[string][]Sample{}}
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
	s.series = parse(data)
	return s, nil
}

// parse reads the lines of a history file, skipping those it cannot read.
func parse(data []byte) map[string][]Sample {
	out := map[string][]Sample{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var l line
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.T <= 0 {
			continue
		}
		for _, raw := range l.D[:min(len(l.D), maxVolumes)] {
			var tuple []json.RawMessage
			if json.Unmarshal(raw, &tuple) != nil || len(tuple) != 3 {
				continue
			}
			var (
				p           string
				total, free int64
			)
			if json.Unmarshal(tuple[0], &p) != nil || json.Unmarshal(tuple[1], &total) != nil ||
				json.Unmarshal(tuple[2], &free) != nil || p == "" || total <= 0 || free < 0 {
				continue
			}
			out[p] = append(out[p], Sample{T: l.T, Total: total, Free: min(free, total)})
		}
	}
	for p, list := range out {
		sort.SliceStable(list, func(i, j int) bool { return list[i].T < list[j].T })
		out[p] = list
	}
	return out
}

// encode writes one round of samples as a line of the file.
func encode(t int64, rs []Reading) ([]byte, error) {
	l := line{T: t, D: make([]json.RawMessage, 0, len(rs))}
	for _, r := range rs {
		raw, err := json.Marshal([]any{r.Path, r.Total, r.Free})
		if err != nil {
			return nil, err
		}
		l.D = append(l.D, raw)
	}
	data, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// Append records a round of samples taken at now. Readings of volumes
// without a size are left out. The file is compacted at most once a day.
func (s *Store) Append(now time.Time, rs []Reading) error {
	rs = slices.DeleteFunc(slices.Clone(rs), func(r Reading) bool { return r.Path == "" || r.Total <= 0 || r.Free < 0 })
	if len(rs) == 0 {
		return nil
	}
	t := now.Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rs {
		list := s.series[r.Path]
		smp := Sample{T: t, Total: r.Total, Free: min(r.Free, r.Total)}
		// Keep the list sorted even if the clock went back.
		i := sort.Search(len(list), func(i int) bool { return list[i].T > t })
		s.series[r.Path] = slices.Insert(list, i, smp)
	}
	if s.path == "" {
		return nil
	}
	// Another Moraina may write the file too (one running as
	// administrator): appending and compacting take a lock, so that a line
	// is not appended to a file being replaced.
	release := fsutil.Lock(s.path)
	defer release()
	if now.Sub(s.compacted) >= compactEvery {
		return s.compactLocked(now)
	}
	data, err := encode(t, rs)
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
	_, werr := f.Write(data)
	return errors.Join(werr, f.Close())
}

// Compact thins out and prunes the history as of now and rewrites the file.
func (s *Store) Compact(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path != "" {
		release := fsutil.Lock(s.path)
		defer release()
	}
	return s.compactLocked(now)
}

// compactLocked compacts the history. The file is read again first and
// its samples merged in, so that those another Moraina appended since this
// one read it are kept. Caller holds s.mu and the file lock.
func (s *Store) compactLocked(now time.Time) error {
	if s.path != "" {
		if data, err := os.ReadFile(s.path); err == nil {
			s.mergeLocked(parse(data))
		}
	}
	for p, list := range s.series {
		list = Downsample(list, now)
		if len(list) == 0 {
			delete(s.series, p)
			continue
		}
		s.series[p] = list
	}
	s.compacted = now
	if s.path == "" {
		return nil
	}
	// Regroup by time into lines.
	rounds := map[int64][]Reading{}
	for p, list := range s.series {
		for _, smp := range list {
			rounds[smp.T] = append(rounds[smp.T], Reading{Path: p, Total: smp.Total, Free: smp.Free})
		}
	}
	times := make([]int64, 0, len(rounds))
	for t := range rounds {
		times = append(times, t)
	}
	slices.Sort(times)
	var buf bytes.Buffer
	for _, t := range times {
		rs := rounds[t]
		slices.SortFunc(rs, func(a, b Reading) int { return cmp.Compare(a.Path, b.Path) })
		data, err := encode(t, rs)
		if err != nil {
			return err
		}
		buf.Write(data)
	}
	return WriteAtomic(s.path, buf.Bytes())
}

// mergeLocked adds the samples of other that the history lacks.
func (s *Store) mergeLocked(other map[string][]Sample) {
	for p, list := range other {
		merged := append(slices.Clone(s.series[p]), list...)
		slices.SortFunc(merged, func(a, b Sample) int {
			return cmp.Or(cmp.Compare(a.T, b.T), cmp.Compare(a.Total, b.Total), cmp.Compare(a.Free, b.Free))
		})
		s.series[p] = slices.Compact(merged)
	}
}

// Retention says how long samples are kept at which resolution.
type Retention struct {
	// Full: samples younger than this are kept as taken.
	Full time.Duration
	// Hourly: up to this age one sample an hour is kept, then one a day.
	Hourly time.Duration
	// All: older samples are dropped.
	All time.Duration
}

// DefaultRetention is the free space history's retention.
var DefaultRetention = Retention{Full: KeepFull, Hourly: KeepHourly, All: KeepAll}

// Downsample returns the samples (sorted by time) as kept at now: those
// younger than KeepFull as they are, then the last of each hour up to
// KeepHourly, then the last of each day up to KeepAll; older ones and
// those in the future (more than a day ahead) are dropped.
func Downsample(list []Sample, now time.Time) []Sample {
	return DownsampleFunc(list, now, DefaultRetention, func(s Sample) int64 { return s.T })
}

// DownsampleFunc thins out any kind of sample like Downsample, with the
// retention r; at returns a sample's time in Unix seconds. list must be
// sorted by time.
func DownsampleFunc[T any](list []T, now time.Time, r Retention, at func(T) int64) []T {
	n := now.Unix()
	full := n - int64(r.Full/time.Second)
	hourly := n - int64(r.Hourly/time.Second)
	oldest := n - int64(r.All/time.Second)
	out := make([]T, 0, len(list))
	for i, smp := range list {
		t := at(smp)
		if t < oldest || t > n+86400 {
			continue
		}
		if t >= full {
			out = append(out, smp)
			continue
		}
		bucket := int64(3600)
		if t < hourly {
			bucket = 86400
		}
		// Keep the last sample of its bucket: skip it if the next one
		// falls into the same bucket (and the same resolution band).
		if i+1 < len(list) {
			next := at(list[i+1])
			nb := int64(3600)
			if next < hourly {
				nb = 86400
			}
			if next < full && nb == bucket && floorDiv(next, bucket) == floorDiv(t, bucket) {
				continue
			}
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

// Get returns the samples of the volume at path taken at or after since
// (Unix seconds), at most maxPoints of them (0 for all): when there are
// more, they are thinned out evenly, always keeping the newest.
func (s *Store) Get(path string, since int64, maxPoints int) []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	return thin(after(s.series[path], since), maxPoints)
}

// All returns the history of every volume, like Get, sorted by path.
func (s *Store) All(since int64, maxPoints int) []Series {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Series, 0, len(s.series))
	for p, list := range s.series {
		if got := thin(after(list, since), maxPoints); len(got) > 0 {
			out = append(out, Series{Path: p, Samples: got})
		}
	}
	slices.SortFunc(out, func(a, b Series) int { return cmp.Compare(a.Path, b.Path) })
	return out
}

// Last returns when the newest sample of any volume was taken, the zero
// time if there is none.
func (s *Store) Last() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	var t int64
	for _, list := range s.series {
		if len(list) > 0 {
			t = max(t, list[len(list)-1].T)
		}
	}
	if t == 0 {
		return time.Time{}
	}
	return time.Unix(t, 0)
}

// after returns a copy of the samples at or after since.
func after(list []Sample, since int64) []Sample {
	i := sort.Search(len(list), func(i int) bool { return list[i].T >= since })
	return slices.Clone(list[i:])
}

// thin keeps at most n samples, evenly spread, the newest always among them.
func thin(list []Sample, n int) []Sample {
	if n <= 0 || len(list) <= n {
		if list == nil {
			return []Sample{}
		}
		return list
	}
	if n == 1 {
		return list[len(list)-1:]
	}
	out := make([]Sample, 0, n)
	last := len(list) - 1
	for i := range n {
		out = append(out, list[i*last/(n-1)])
	}
	return out
}

// WriteAtomic writes data to path through a temporary file and a rename.
func WriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	// Flushed before the rename: after a power cut the file is the old one
	// or the new one, never an empty one.
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}
