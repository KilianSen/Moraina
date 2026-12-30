package health

import (
	"math"
	"strings"
	"testing"
	"time"

	"moraina/internal/drive"
)

// wearHistory returns samples every 6 hours over days, the wear rising by
// perDay percent a day from start (counted in whole percents, as drives do).
func wearHistory(now time.Time, days int, start, perDay float64) []Sample {
	var list []Sample
	t0 := now.Add(-time.Duration(days) * 24 * time.Hour)
	for at := t0; !at.After(now); at = at.Add(6 * time.Hour) {
		d := at.Sub(t0).Hours() / 24
		list = append(list, Sample{T: at.Unix(), PercentUsed: new(int(math.Floor(start + perDay*d)))})
	}
	return list
}

func TestForecastWearSteady(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	// 8 months, from 20% at 1% every 10 days.
	f := ForecastWear(wearHistory(now, 240, 20, 0.1))
	if !f.Available || f.Confidence != ConfidenceGood {
		t.Fatalf("forecast %+v", f)
	}
	if f.RatePerDay < 0.09 || f.RatePerDay > 0.11 {
		t.Errorf("rate %v", f.RatePerDay)
	}
	if f.RateLow > f.RatePerDay || f.RateHigh < f.RatePerDay {
		t.Errorf("range %v..%v around %v", f.RateLow, f.RateHigh, f.RatePerDay)
	}
	// 44% now: 46 points to 90% at 0.1 a day.
	if f.Used != 44 || f.To90 == nil || f.To90.Days < 420 || f.To90.Days > 500 {
		t.Errorf("used %d, to 90%% %+v", f.Used, f.To90)
	}
	if f.To90.Early > f.To90.Days || f.To90.Late == nil || *f.To90.Late < f.To90.Days {
		t.Errorf("to 90%% bounds %+v", f.To90)
	}
	if f.To100 == nil || f.To100.Days <= f.To90.Days {
		t.Errorf("to 100%% %+v", f.To100)
	}
	// The 12-week window.
	if f.BasisDays < 83 || f.BasisDays > 85 {
		t.Errorf("basis %v days", f.BasisDays)
	}
}

func TestForecastWearOutliers(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	list := wearHistory(now, 120, 10, 0.05)
	// A few odd readings do not move the estimate.
	for _, i := range []int{100, 250, 400} {
		list[i].PercentUsed = new(99)
	}
	f := ForecastWear(list)
	if !f.Available || f.RatePerDay < 0.04 || f.RatePerDay > 0.06 {
		t.Errorf("forecast with outliers %+v", f)
	}
}

func TestForecastWearSlowUsesWholeHistory(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	// 1% every 90 days for a year: under 2 points in the last 12 weeks.
	f := ForecastWear(wearHistory(now, 365, 3, 1.0/90))
	if !f.Available || f.BasisDays < 360 {
		t.Fatalf("forecast %+v", f)
	}
	if f.RatePerDay < 0.008 || f.RatePerDay > 0.014 {
		t.Errorf("rate %v", f.RatePerDay)
	}
}

func TestForecastWearNone(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	if f := ForecastWear(nil); f.Available || f.Reason != NoForecastNoData {
		t.Errorf("no data: %+v", f)
	}
	if f := ForecastWear([]Sample{{T: 1, Temperature: new(30)}}); f.Reason != NoForecastNoData {
		t.Errorf("no wear figure: %+v", f)
	}
	// Five days, even if wearing fast.
	if f := ForecastWear(wearHistory(now, 5, 10, 1)); f.Available || f.Reason != NoForecastShort {
		t.Errorf("five days: %+v", f)
	}
	// Two readings a week apart.
	two := []Sample{{T: now.Unix() - 8*daySeconds, PercentUsed: new(1)}, {T: now.Unix(), PercentUsed: new(3)}}
	if f := ForecastWear(two); f.Available || f.Reason != NoForecastShort {
		t.Errorf("two readings: %+v", f)
	}
	// A year without wear.
	if f := ForecastWear(wearHistory(now, 365, 2, 0)); f.Available || f.Reason != NoForecastNoWear {
		t.Errorf("no wear: %+v", f)
	}
	// Short and rough: 12 days, 3 points.
	f := ForecastWear(wearHistory(now, 12, 50, 0.3))
	if !f.Available || f.Confidence != ConfidenceRough {
		t.Errorf("12 days: %+v", f)
	}
}

func TestForecastWearPastLevels(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	f := ForecastWear(wearHistory(now, 100, 88, 0.05))
	if !f.Available || f.To90 == nil || f.To90.Days != 0 || f.To100 == nil || f.To100.Days == 0 {
		t.Errorf("past 90%%: %+v %+v", f.To90, f.To100)
	}
	f = ForecastWear(wearHistory(now, 100, 101, 0.05))
	if f.To100 == nil || f.To100.Days != 0 {
		t.Errorf("past 100%%: %+v", f.To100)
	}
}

func TestCounterWarnings(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var list []Sample
	// 60 days of a disk: pending sectors start rising 5 days ago; CRC
	// errors rose 20 days ago; reallocated stays at 8.
	for d := 60; d >= 0; d-- {
		pending := int64(0)
		if d < 5 {
			pending = int64(5-d) * 2
		}
		crc := int64(1)
		if d < 20 {
			crc = 3
		}
		list = append(list, Sample{
			T: now.Unix() - int64(d)*daySeconds, Pending: new(pending), CRCErrors: new(crc), Reallocated: new(int64(8)),
		})
	}
	ws := counterWarnings(list, now)
	if len(ws) != 2 {
		t.Fatalf("warnings %+v", ws)
	}
	if w := ws[0]; w.Kind != "pending" || w.Level != LevelWarn || w.From != 0 || w.To != 10 || !strings.Contains(w.Text, "last week") {
		t.Errorf("pending %+v", w)
	}
	if w := ws[1]; w.Kind != "crc" || w.Level != LevelInfo || w.From != 1 || w.To != 3 || !strings.Contains(w.Text, "30 days") {
		t.Errorf("crc %+v", w)
	}
	// A history of 3 days compares against its start.
	if ws := counterWarnings(list[58:], now); len(ws) != 1 || ws[0].From != 6 {
		t.Errorf("short history %+v", ws)
	}
	// One sample: nothing to compare.
	if ws := counterWarnings(list[60:], now); len(ws) != 0 {
		t.Errorf("one sample %+v", ws)
	}
}

func TestTempWarnings(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var list []Sample
	for h := 30 * 24; h >= 0; h -= 6 {
		temp := 38
		if h < 7*24 {
			temp = 46
			if h%12 == 0 {
				temp = 52 // hot twice a day
			}
		}
		list = append(list, Sample{T: now.Unix() - int64(h)*3600, Temperature: new(temp)})
	}
	ws := tempWarnings(list, now, 50)
	if len(ws) != 2 || ws[0].Kind != "hot" || ws[1].Kind != "warmer" || ws[1].From != 38 {
		t.Fatalf("warnings %+v", ws)
	}
	if ws := tempWarnings(list, now, 60); len(ws) != 1 || ws[0].Kind != "warmer" {
		t.Errorf("higher limit %+v", ws)
	}
	if ws := tempWarnings(list[:10], now, 30); len(ws) != 0 {
		t.Errorf("old readings only %+v", ws)
	}
}

func TestTrendsOf(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	list := wearHistory(now, 240, 20, 0.1)
	tr := trendsOf(list, now, TrendOptions{Since: now.Add(-30 * 24 * time.Hour).Unix(), MaxPoints: 50})
	if tr.Total != len(list) || tr.First != list[0].T || len(tr.Samples) > 50 || len(tr.Samples) < 40 {
		t.Errorf("samples %d of %d", len(tr.Samples), tr.Total)
	}
	if tr.Samples[0].T < now.Add(-30*24*time.Hour).Unix() || !tr.Forecast.Available || tr.TempLimit != tempSSD || tr.Warnings == nil {
		t.Errorf("trends %+v", tr.Forecast)
	}
	empty := trendsOf(nil, now, TrendOptions{TempLimit: 45})
	if empty.Samples == nil || empty.Total != 0 || empty.TempLimit != 45 || empty.Forecast.Available {
		t.Errorf("empty %+v", empty)
	}
}

func TestDefaultTempLimit(t *testing.T) {
	if DefaultTempLimit(drive.KindHDD, nil) != tempHDD || DefaultTempLimit(drive.KindSSD, nil) != tempSSD ||
		DefaultTempLimit(drive.KindSSD, new(70)) != 70 || DefaultTempLimit(drive.KindHDD, new(0)) != tempHDD {
		t.Error("limits")
	}
}

func TestTempLimitForUser(t *testing.T) {
	lim := Limits{TempHDD: 45, TempSSD: 55}
	if TempLimitFor(drive.KindHDD, new(60), lim) != 45 || TempLimitFor(drive.KindSSD, new(70), lim) != 55 ||
		TempLimitFor(drive.KindSSD, new(70), Limits{TempHDD: 45}) != 70 || TempLimitFor(drive.KindHDD, nil, Limits{TempSSD: 55}) != tempHDD {
		t.Error("user limits not applied per kind")
	}
}
