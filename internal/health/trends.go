package health

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"moraina/internal/drive"
)

// Trends: what a drive's history says about where it is going.
//
//   - The wear forecast fits the endurance used (percent) against time with
//     a long-baseline Theil–Sen estimator: the median slope of the pairs of
//     daily values at least half the window apart. The median ignores odd
//     readings; the long baseline keeps the drive's whole-percent steps
//     from dominating. The window is the last 12 weeks, the whole history
//     when the wear moved less than two points in them. Its uncertainty is
//     the wider of the pair slopes' quartiles and the one-percent steps
//     (the drive may be just below the next step, or just past the last).
//     No rated TBW is assumed: only the drive's own wear figure is used.
//   - No forecast from less than a week or fewer than three readings, nor
//     when the wear has not moved at all.
//   - Counter warnings: an error counter (reallocated, pending,
//     uncorrectable, CRC, reported, media errors) that rose in the last
//     week, or, less loudly, in the last 30 days.
//   - Temperature: often at or above the limit in the last week, or
//     running clearly warmer than in the weeks before.

// Forecast parameters.
const (
	forecastWindow  = 12 * 7 * 24 * time.Hour
	forecastMinSpan = 7 * 24 * time.Hour
	forecastMinPts  = 3
	// forecastMinMove is how many points the wear must move in the window
	// for the window alone to be used.
	forecastMinMove = 2
	// forecastMaxDays caps an estimate (100 years).
	forecastMaxDays = 100 * 365
	// wearLow is the wear at which "10% left" is reached.
	wearLow = 90
)

// Confidence of a forecast.
const (
	ConfidenceRough = "rough"
	ConfidenceFair  = "fair"
	ConfidenceGood  = "good"
)

// Why there is no forecast.
const (
	NoForecastNoData = "no-data" // the drive gives no wear figure
	NoForecastShort  = "short"   // less than a week, or fewer than three readings
	NoForecastNoWear = "no-wear" // the wear has not moved
)

// ETA is when a wear level is reached at the current rate, in days from
// the last reading: Days at the fitted rate, Early at the fastest rate the
// data allows, Late at the slowest (nil: possibly never). 0 when it
// already is. Capped at a hundred years.
type ETA struct {
	Days  int  `json:"days"`
	Early int  `json:"early"`
	Late  *int `json:"late"`
}

// Forecast is the wear forecast of a drive.
type Forecast struct {
	// Available: there is an estimate; else Reason says why not.
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
	// From and To bound the readings it is based on (Unix seconds);
	// BasisDays is their span in days, Points how many daily values.
	From      int64   `json:"from"`
	To        int64   `json:"to"`
	BasisDays float64 `json:"basisDays"`
	Points    int     `json:"points"`
	// Used is the last wear reading, percent.
	Used int `json:"used"`
	// Fitted is the fitted wear at To; RatePerDay the fitted rate in
	// percent a day, between RateLow and RateHigh.
	Fitted     float64 `json:"fitted"`
	RatePerDay float64 `json:"ratePerDay"`
	RateLow    float64 `json:"rateLow"`
	RateHigh   float64 `json:"rateHigh"`
	// To90 is when 90% is used (10% of the rated endurance left), To100
	// when all of it is.
	To90  *ETA `json:"to90"`
	To100 *ETA `json:"to100"`
	// Confidence: rough, fair or good, from the span and how far the
	// wear moved.
	Confidence string `json:"confidence"`
}

// TrendWarning is something the history shows getting worse.
type TrendWarning struct {
	// Kind: reallocated, pending, uncorrectable, crc, reported, media,
	// hot (often above the limit) or warmer.
	Kind  string `json:"kind"`
	Level string `json:"level"`
	Title string `json:"title"`
	Text  string `json:"text"`
	// From and To are the values compared, Since when From was read
	// (Unix seconds).
	From  int64 `json:"from"`
	To    int64 `json:"to"`
	Since int64 `json:"since"`
}

// Trends is a drive's history with its forecast and warnings.
type Trends struct {
	// Samples are those asked for (merged down to at most the points
	// asked for), oldest first.
	Samples []Sample `json:"samples"`
	// First is when the history begins (Unix seconds, 0 if empty), Total
	// how many samples it has.
	First    int64          `json:"first"`
	Total    int            `json:"total"`
	Forecast Forecast       `json:"forecast"`
	Warnings []TrendWarning `json:"warnings"`
	// TempLimit is the temperature the warnings measure against, °C.
	TempLimit int `json:"tempLimit"`
}

// TrendOptions select what Trends returns.
type TrendOptions struct {
	// Since and MaxPoints select the samples returned (Unix seconds; 0
	// for all); the forecast and warnings use the whole history.
	Since     int64
	MaxPoints int
	// TempLimit is the temperature the warnings measure against (see
	// TempLimit); 0 for the SSD default.
	TempLimit int
}

// DefaultTempLimit is the temperature above which a drive counts as hot
// without limits of the user's: its own warning limit if it has one, else
// 60 °C for SSDs and 50 °C for hard disks (as the advice).
func DefaultTempLimit(kind drive.Kind, warning *int) int {
	return TempLimitFor(kind, warning, Limits{})
}

// TempLimitFor is the temperature above which a drive counts as hot with
// the user's limits: the user's limit for its kind, else DefaultTempLimit.
// The verdict and the advice use the same rule.
func TempLimitFor(kind drive.Kind, warning *int, lim Limits) int {
	limit, _ := tempLimit(&Health{TempWarning: warning}, kind, lim)
	return limit
}

// Trends returns the drive's history, forecast and warnings as of now.
func (s *History) Trends(id string, now time.Time, opt TrendOptions) Trends {
	all := s.Get(id, 0, 0)
	return trendsOf(all, now, opt)
}

func trendsOf(all []Sample, now time.Time, opt TrendOptions) Trends {
	limit := opt.TempLimit
	if limit <= 0 {
		limit = tempSSD
	}
	i := sort.Search(len(all), func(i int) bool { return all[i].T >= opt.Since })
	tr := Trends{
		Samples:   slices.Clone(thinMerge(all[i:], opt.MaxPoints)),
		Total:     len(all),
		Forecast:  ForecastWear(all),
		Warnings:  []TrendWarning{},
		TempLimit: limit,
	}
	if tr.Samples == nil {
		tr.Samples = []Sample{}
	}
	if len(all) > 0 {
		tr.First = all[0].T
	}
	tr.Warnings = append(tr.Warnings, counterWarnings(all, now)...)
	tr.Warnings = append(tr.Warnings, tempWarnings(all, now, limit)...)
	return tr
}

type point struct{ t, v float64 }

// dailyWear returns the last wear value of each day (UTC), in days.
func dailyWear(list []Sample) []point {
	var out []point
	for i := range list {
		s := &list[i]
		if s.PercentUsed == nil {
			continue
		}
		p := point{float64(s.T) / daySeconds, float64(*s.PercentUsed)}
		if n := len(out); n > 0 && math.Floor(out[n-1].t) == math.Floor(p.t) {
			out[n-1] = p
			continue
		}
		out = append(out, p)
	}
	return out
}

// ForecastWear estimates when the drive's rated endurance runs out, from
// its history (oldest first).
func ForecastWear(list []Sample) Forecast {
	pts := dailyWear(list)
	if len(pts) == 0 {
		return Forecast{Reason: NoForecastNoData}
	}
	last := pts[len(pts)-1]
	f := Forecast{Used: int(last.v), To: int64(last.t * daySeconds)}
	f.From = int64(pts[0].t * daySeconds)
	f.Points = len(pts)
	f.BasisDays = last.t - pts[0].t
	if len(pts) < forecastMinPts || f.BasisDays < forecastMinSpan.Hours()/24 {
		f.Reason = NoForecastShort
		return f
	}
	// The window: the last 12 weeks, unless the wear barely moved in them.
	win := pts
	start := last.t - forecastWindow.Hours()/24
	if j := sort.Search(len(pts), func(i int) bool { return pts[i].t >= start }); j > 0 {
		w := pts[j:]
		if len(w) >= forecastMinPts && w[len(w)-1].v-w[0].v >= forecastMinMove {
			win = w
		}
	}
	f.From = int64(win[0].t * daySeconds)
	f.Points = len(win)
	f.BasisDays = last.t - win[0].t
	move := win[len(win)-1].v - win[0].v
	if move <= 0 {
		f.Reason = NoForecastNoWear
		return f
	}
	slope, q1, q3, ok := longTheilSen(win)
	if !ok || slope <= 0 {
		f.Reason = NoForecastNoWear
		return f
	}
	span := f.BasisDays
	f.Available = true
	f.RatePerDay = slope
	f.RateLow = math.Max(0, math.Min(q1, (move-1)/span))
	f.RateHigh = math.Max(q3, (move+1)/span)
	// The fitted line through the median of the residuals.
	res := make([]float64, len(win))
	for i, p := range win {
		res[i] = p.v - slope*p.t
	}
	f.Fitted = median(res) + slope*last.t
	// Never report less wear than the drive does, nor a level it has
	// passed as still ahead.
	f.Fitted = math.Min(math.Max(f.Fitted, last.v), last.v+0.99)
	f.To90 = eta(wearLow, f)
	f.To100 = eta(wearOut, f)
	switch {
	case span < 30 || move < 3:
		f.Confidence = ConfidenceRough
	case span < 60 || move < 5:
		f.Confidence = ConfidenceFair
	default:
		f.Confidence = ConfidenceGood
	}
	return f
}

func eta(level float64, f Forecast) *ETA {
	if f.Fitted >= level || float64(f.Used) >= level {
		return &ETA{Late: new(0)}
	}
	days := func(rate float64) int {
		if rate <= 0 {
			return forecastMaxDays
		}
		return int(math.Min(math.Round((level-f.Fitted)/rate), forecastMaxDays))
	}
	e := &ETA{Days: days(f.RatePerDay), Early: days(f.RateHigh)}
	if f.RateLow > 0 {
		e.Late = new(days(f.RateLow))
	}
	return e
}

// longTheilSen returns the median slope, and its quartiles, of the pairs
// of points at least half the span apart; ok is false with no such pair.
func longTheilSen(pts []point) (slope, q1, q3 float64, ok bool) {
	span := pts[len(pts)-1].t - pts[0].t
	minGap := span / 2
	var slopes []float64
	for i := range pts {
		for j := len(pts) - 1; j > i && pts[j].t-pts[i].t >= minGap; j-- {
			slopes = append(slopes, (pts[j].v-pts[i].v)/(pts[j].t-pts[i].t))
		}
	}
	if len(slopes) == 0 {
		return 0, 0, 0, false
	}
	slices.Sort(slopes)
	return quantile(slopes, 0.5), quantile(slopes, 0.25), quantile(slopes, 0.75), true
}

// quantile of sorted values, interpolated.
func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := q * float64(len(sorted)-1)
	i := int(pos)
	if i >= len(sorted)-1 {
		return sorted[len(sorted)-1]
	}
	return sorted[i] + (sorted[i+1]-sorted[i])*(pos-float64(i))
}

func median(v []float64) float64 {
	s := slices.Clone(v)
	slices.Sort(s)
	return quantile(s, 0.5)
}

// The counters watched for a rise, worst first.
var trendCounters = []struct {
	kind, level, name, why string
	get                    func(Sample) *int64
}{
	{"media", LevelWarn, "Media errors", "data the drive could not read back correctly", func(s Sample) *int64 { return s.MediaErrors }},
	{"pending", LevelWarn, "Pending sectors", "unreadable sectors waiting to be replaced", func(s Sample) *int64 { return s.Pending }},
	{"uncorrectable", LevelWarn, "Uncorrectable sectors", "sectors the drive's own scan could not read", func(s Sample) *int64 { return s.Uncorrectable }},
	{"reallocated", LevelWarn, "Reallocated sectors", "sectors replaced with spares", func(s Sample) *int64 { return s.Reallocated }},
	{"reported", LevelWarn, "Reported errors", "reads the drive could not correct", func(s Sample) *int64 { return s.Reported }},
	{"crc", LevelInfo, "CRC errors", "data garbled in the cable or connector", func(s Sample) *int64 { return s.CRCErrors }},
}

// Counter windows.
const (
	weekWindow  = 7 * 24 * time.Hour
	monthWindow = 30 * 24 * time.Hour
)

// counterWarnings reports the error counters that rose in the last week
// (or, as information, in the last 30 days).
func counterWarnings(list []Sample, now time.Time) []TrendWarning {
	var out []TrendWarning
	for _, c := range trendCounters {
		cur, curAt, ok := lastOf(list, c.get, now.Unix())
		if !ok {
			continue
		}
		for _, w := range []struct {
			d     time.Duration
			label string
		}{{weekWindow, "in the last week"}, {monthWindow, "in the last 30 days"}} {
			base, at, ok := baseOf(list, c.get, now.Add(-w.d).Unix(), curAt)
			if !ok || cur <= base {
				continue
			}
			level := c.level
			if w.d == monthWindow {
				level = LevelInfo
			}
			text := fmt.Sprintf("%s (%s) went from %d to %d %s.", c.name, c.why, base, cur, w.label)
			if c.kind == "crc" {
				text += " Check or replace the cable; the disk itself is usually fine."
			} else if level == LevelWarn {
				text += " A count that keeps rising is a drive on its way out: back up what matters on it."
			}
			out = append(out, TrendWarning{
				Kind: c.kind, Level: level, Title: c.name + " are rising", Text: text,
				From: base, To: cur, Since: at,
			})
			break
		}
	}
	return out
}

// lastOf returns the newest value of a counter at or before now.
func lastOf(list []Sample, get func(Sample) *int64, now int64) (v, at int64, ok bool) {
	for i := range slices.Backward(list) {
		if list[i].T <= now+daySeconds {
			if p := get(list[i]); p != nil {
				return *p, list[i].T, true
			}
		}
	}
	return 0, 0, false
}

// baseOf returns the value a counter is compared against: the newest at or
// before from, or the oldest after it when the history starts later (if
// it is older than before).
func baseOf(list []Sample, get func(Sample) *int64, from, before int64) (v, at int64, ok bool) {
	var first *Sample
	for i := range list {
		s := &list[i]
		p := get(*s)
		if p == nil || s.T >= before {
			continue
		}
		if s.T <= from {
			v, at, ok = *p, s.T, true
			continue
		}
		if !ok && first == nil {
			first = s
		}
	}
	if ok {
		return v, at, true
	}
	if first != nil {
		return *get(*first), first.T, true
	}
	return 0, 0, false
}

// Temperature trend parameters.
const (
	// hotShare is the share of the last week's readings at or above the
	// limit that counts as often.
	hotShare = 0.25
	// hotMinReadings: fewer readings in the week say nothing.
	hotMinReadings = 4
	// warmerBy is how much warmer, °C, the last week's average must be
	// than the 3 weeks before to be told.
	warmerBy = 5
)

func tempWarnings(list []Sample, now time.Time, limit int) []TrendWarning {
	weekAgo := now.Add(-weekWindow).Unix()
	monthAgo := now.Add(-monthWindow).Unix()
	var recent, before []int
	hot := 0
	for i := range list {
		s := &list[i]
		if s.Temperature == nil || s.T > now.Unix()+daySeconds {
			continue
		}
		hi := *s.Temperature
		if s.TempMax != nil {
			hi = *s.TempMax
		}
		switch {
		case s.T >= weekAgo:
			recent = append(recent, *s.Temperature)
			if hi >= limit {
				hot++
			}
		case s.T >= monthAgo:
			before = append(before, *s.Temperature)
		}
	}
	var out []TrendWarning
	if len(recent) >= hotMinReadings && float64(hot) >= hotShare*float64(len(recent)) {
		out = append(out, TrendWarning{
			Kind: "hot", Level: LevelWarn, Title: fmt.Sprintf("Often at %d °C or more", limit),
			Text: fmt.Sprintf("%d of the last week's %d readings were at or above %d °C. Heat shortens a drive's life: check the airflow around it.", hot, len(recent), limit),
			From: int64(hot), To: int64(len(recent)), Since: weekAgo,
		})
	}
	if len(recent) >= hotMinReadings && len(before) >= hotMinReadings {
		a, b := mean(recent), mean(before)
		if a-b >= warmerBy {
			out = append(out, TrendWarning{
				Kind: "warmer", Level: LevelInfo, Title: "Running warmer",
				Text: fmt.Sprintf("It averaged %.0f °C in the last week, against %.0f °C in the weeks before. A fan, dust or a blocked vent can do that.", a, b),
				From: int64(math.Round(b)), To: int64(math.Round(a)), Since: monthAgo,
			})
		}
	}
	return out
}

func mean(v []int) float64 {
	sum := 0
	for _, x := range v {
		sum += x
	}
	return float64(sum) / float64(len(v))
}
