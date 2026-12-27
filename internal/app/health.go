package app

import (
	"cmp"
	"context"
	"errors"
	"log"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"moraina/internal/diskmap"
	"moraina/internal/drive"
	"moraina/internal/elevate"
	"moraina/internal/health"
	"moraina/internal/settings"
	"moraina/internal/volumes"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Drive health, the disk map's companion: what each physical drive says
// about itself (internal/health), advice about it, and a slow history of
// its wear. Reads run in the background with timeouts and are cached for
// a minute; the history is recorded at most every few hours, when the
// disk history is on, and changes for the worse are notified once when
// health alerts are on.

// Health sampling.
const (
	// healthCacheFor is how long a reading is reused.
	healthCacheFor = time.Minute
	// healthSampleEvery is how often a drive's health is recorded, and
	// how often the drives are looked at in the background.
	healthSampleEvery = 6 * time.Hour
	// healthFirstLook is how long after the start the first background
	// look waits: long enough for the window to come up, short enough
	// that the drive selectors show health marks almost at once. Reading
	// does not wake a sleeping disk, and is cheap next to a scan.
	healthFirstLook = 10 * time.Second
	// healthReadTimeout bounds reading all drives: each drive's read is
	// given up on after health.ReadTimeout (health.Reader).
	healthReadTimeout = health.ReadTimeout
	// healthReadGrace is how much longer than healthReadTimeout a whole
	// reading may take (finding the drives included) before the last
	// reports are shown instead.
	healthReadGrace = 10 * time.Second
	// healthRecentSamples is how many samples a report carries.
	healthRecentSamples = 20
)

// EventHealth is emitted with KnownHealth's verdicts whenever drives have
// been read, so that the drive lists' health indicators follow without
// asking for a reading themselves.
const EventHealth = "health:changed"

func init() {
	application.RegisterEvent[[]DriveVerdict](EventHealth)
}

// HealthReport is the health of one physical drive.
type HealthReport struct {
	// ID identifies the drive across restarts (a hash of model and
	// serial); HealthHistory takes it.
	ID string `json:"id"`
	// Device is the OS device: \\.\PhysicalDrive0, /dev/nvme0n1, disk0.
	Device string `json:"device"`
	// Volumes are the drives or mount points on it.
	Volumes []string         `json:"volumes"`
	Drive   drive.Info       `json:"drive"`
	Health  health.Health    `json:"health"`
	Advice  []diskmap.Advice `json:"advice"`
	// Verdict is the overall health: good, watch, replace soon, unknown,
	// with its reasons.
	Verdict health.Verdict `json:"verdict"`
	// Summary is what the history says: write rate, wear rate, estimate.
	Summary health.Summary `json:"summary"`
	// Recent are the latest history samples, oldest first.
	Recent []health.Sample `json:"recent"`
	// Elevated: running as administrator (root).
	Elevated bool `json:"elevated"`
	// HistoryOn: the history is recorded (the disk history setting).
	HistoryOn bool `json:"historyOn"`
	// ReadAt is when the drive was read, Unix seconds.
	ReadAt int64 `json:"readAt"`
}

// HealthService is the API for drive health.
type HealthService struct {
	prefs  *settings.Store
	notify *notifier
	hist   *health.History
	alerts *health.Alerts

	mu       sync.Mutex
	cache    []HealthReport
	cachedAt time.Time
	// reading is closed when the read in progress ends; nil when none runs.
	reading chan struct{}
	// one holds single-drive readings (DriveHealth), by device.
	one map[string]HealthReport
	// last is the last reading with figures of each drive, by device: a
	// drive found asleep, or not answering, shows it marked as stale.
	last map[string]HealthReport
	// sampling is what the sampler depends on, as last seen.
	sampling samplingSettings

	// recordMu makes recording (Due, then Append; the alerts) one step.
	recordMu sync.Mutex
	// reader reads each drive, one read per drive at a time.
	reader health.Reader
	// selftest runs the drives' self-tests (health_selftest.go).
	selftest selfTester

	wake chan struct{}
	// read replaces reading the drives in tests; readDisk reading one
	// drive, discover finding the drive of a path; deadline is how long a
	// whole reading may take.
	read     func(ctx context.Context) []HealthReport
	readDisk func(ctx context.Context, dev health.Device, smartctl string) health.Health
	discover func(paths []string) []health.Disk
	deadline time.Duration
}

// samplingSettings are the settings the background sampler depends on.
type samplingSettings struct {
	alerts  bool
	minutes int
}

func samplingOf(in settings.Integration) samplingSettings {
	return samplingSettings{alerts: in.HealthAlerts, minutes: in.HistoryMinutes}
}

// newHealthService creates the service; notify is shared with the
// integration service (one notifications service per app).
func newHealthService(prefs *settings.Store, notify *notifier) *HealthService {
	s := &HealthService{
		prefs: prefs, notify: notify, wake: make(chan struct{}, 1),
		one: map[string]HealthReport{}, last: map[string]HealthReport{},
		sampling: samplingOf(prefs.Get().Integration),
		discover: health.Discover, deadline: healthReadTimeout + healthReadGrace,
	}
	s.readDisk = s.reader.Read
	path, err := health.HistoryPath()
	if err != nil {
		log.Printf("health history: no config folder, history is not saved: %v", err)
	}
	if s.hist, err = health.OpenHistory(path); err != nil {
		log.Printf("health history: %v", err)
	}
	alertsPath, _ := health.AlertsPath()
	s.alerts = health.OpenAlerts(alertsPath)
	return s
}

// ServiceStartup starts the background sampler.
func (s *HealthService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if app := application.Get(); app != nil {
		app.Event.On(EventSettings, func(*application.CustomEvent) {
			if !s.samplingChanged() {
				return // the theme or anything else the sampler does not use
			}
			select {
			case s.wake <- struct{}{}:
			default:
			}
		})
	}
	go s.sampler(ctx)
	return nil
}

// samplingChanged reports whether the settings the sampler depends on (the
// health alerts, the history interval) changed since it last looked, and
// remembers them.
func (s *HealthService) samplingChanged() bool {
	cur := samplingOf(s.prefs.Get().Integration)
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := cur != s.sampling
	s.sampling = cur
	return changed
}

// sampleOn reports whether the background sampler has anything to do.
func sampleOn(in settings.Integration) bool {
	return in.HistoryMinutes > 0 || in.HealthAlerts
}

// sampler looks at the drives once shortly after the start, so that the
// drive selectors can show health marks, and then every healthSampleEvery
// while the history or health alerts are on. What a look records or
// notifies is decided by record, from the same settings.
func (s *HealthService) sampler(ctx context.Context) {
	timer := time.NewTimer(healthFirstLook)
	defer timer.Stop()
	first := true
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
			// Health alerts or the history were turned on or changed.
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(healthFirstLook)
			continue
		case <-timer.C:
		}
		if first || sampleOn(s.prefs.Get().Integration) {
			s.reports(true)
		}
		first = false
		timer.Reset(healthSampleEvery)
	}
}

// DrivesHealth returns the health of every physical drive behind the
// listed volumes, each drive once with its volumes. A reading less than a
// minute old is reused.
func (s *HealthService) DrivesHealth() []HealthReport {
	return s.judgeAll(s.reports(false))
}

// RefreshHealth reads the drives again, like DrivesHealth without the
// cache.
func (s *HealthService) RefreshHealth() []HealthReport {
	return s.judgeAll(s.reports(true))
}

// errNoDrive is returned for a path on no physical drive Moraina can ask.
var errNoDrive = errors.New("this folder is not on a local drive whose health can be read")

// DriveHealth returns the health of the drive the path is on. It reads
// that drive only (a fresh reading of all drives is reused), and reuses a
// reading less than a minute old.
func (s *HealthService) DriveHealth(path string) (HealthReport, error) {
	r, err := s.driveHealth(path)
	if err != nil {
		return r, err
	}
	return s.judged(r, s.prefs.Get().Integration), nil
}

func (s *HealthService) driveHealth(path string) (HealthReport, error) {
	target := path
	if v, ok := volumeOf(path); ok {
		if v.Network {
			return HealthReport{}, errNoDrive
		}
		target = v.Path
		if r, ok := s.cachedFor(v.Path); ok {
			return r, nil
		}
	}
	disks := s.discover([]string{target})
	if len(disks) == 0 {
		return HealthReport{}, errNoDrive
	}
	d := &disks[0]
	key := deviceKey(d.Path)
	s.mu.Lock()
	if r, ok := s.one[key]; ok && time.Since(time.Unix(r.ReadAt, 0)) < healthCacheFor {
		s.mu.Unlock()
		return r, nil
	}
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), healthReadTimeout)
	defer cancel()
	now := time.Now()
	rs := s.carryOver([]HealthReport{s.report(ctx, d, health.FindSmartctl(), now)})
	s.record(now, rs)
	r := s.withHistory(rs[0], now)
	s.mu.Lock()
	s.one[key] = r
	s.mu.Unlock()
	s.announce()
	return r, nil
}

// cachedFor returns the drive of the volume from a reading of all drives
// that is fresh enough.
func (s *HealthService) cachedFor(volume string) (HealthReport, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache == nil || time.Since(s.cachedAt) >= healthCacheFor {
		return HealthReport{}, false
	}
	for i := range s.cache {
		if slices.ContainsFunc(s.cache[i].Volumes, func(p string) bool { return samePath(p, volume) }) {
			return s.cache[i], true
		}
	}
	return HealthReport{}, false
}

// DriveSerial returns the serial number of the drive with this health ID,
// from its last reading: the reports leave it out, it is shown only when
// the user asks to see it.
func (s *HealthService) DriveSerial(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rs := range [][]HealthReport{s.cache, slices.Collect(maps.Values(s.one)), slices.Collect(maps.Values(s.last))} {
		for i := range rs {
			if rs[i].ID == id && id != "" {
				return rs[i].Health.Serial, nil
			}
		}
	}
	return "", errors.New("the drive has not been read: open its health again")
}

// DriveVerdict is a drive's verdict from its last reading, for the health
// indicators of the drive lists (KnownHealth).
type DriveVerdict struct {
	// ID is the drive's health ID ("" if it gave none), Device its OS
	// device; Drive health opens at either.
	ID     string `json:"id"`
	Device string `json:"device"`
	// Name is the drive's model, else its device.
	Name string `json:"name"`
	// Volumes are the drives or mount points on it.
	Volumes []string       `json:"volumes"`
	Verdict health.Verdict `json:"verdict"`
	// Asleep: the drive was left asleep at its last reading; the verdict
	// is then of the figures before (Verdict.StaleAt), if any.
	Asleep bool `json:"asleep"`
	// ReadAt is when the drive was last read, Unix seconds.
	ReadAt int64 `json:"readAt"`
}

// KnownHealth returns the verdict of each drive read so far (by Drive
// health, the disk map's badge or the background sampler), from its latest
// reading of any age, judged with the limits now set. It never reads a
// drive, so it never wakes one: before the first reading it is empty.
func (s *HealthService) KnownHealth() []DriveVerdict {
	s.mu.Lock()
	latest := map[string]HealthReport{}
	keep := func(r *HealthReport) {
		k := deviceKey(r.Device)
		if old, ok := latest[k]; !ok || r.ReadAt >= old.ReadAt {
			latest[k] = *r
		}
	}
	for i := range s.cache {
		keep(&s.cache[i])
	}
	for k := range s.one {
		r := s.one[k]
		keep(&r)
	}
	s.mu.Unlock()

	in := s.prefs.Get().Integration
	out := make([]DriveVerdict, 0, len(latest))
	for _, k := range slices.Sorted(maps.Keys(latest)) {
		r := s.judged(latest[k], in)
		out = append(out, DriveVerdict{
			ID: r.ID, Device: r.Device, Name: cmp.Or(r.Health.Name(), r.Drive.Model, r.Device),
			Volumes: slices.Clone(r.Volumes), Verdict: r.Verdict, Asleep: r.Health.Asleep, ReadAt: r.ReadAt,
		})
	}
	return out
}

// announce tells the frontend the verdicts known now (EventHealth).
func (s *HealthService) announce() {
	if app := application.Get(); app != nil {
		app.Event.Emit(EventHealth, s.KnownHealth())
	}
}

// deviceKey is a device's key in the per-device maps.
func deviceKey(dev string) string { return strings.ToLower(dev) }

// carryOver keeps, for each drive that gave no figures now (asleep, or not
// answering), the figures of its last reading that had some, marked as
// stale; and remembers the readings that had figures.
func (s *HealthService) carryOver(rs []HealthReport) []HealthReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range rs {
		r := &rs[i]
		key := deviceKey(r.Device)
		if r.Health.HasData() && r.Health.StaleAt == 0 {
			s.last[key] = *r
			continue
		}
		prev, ok := s.last[key]
		if !ok {
			continue
		}
		h := health.CarryOver(r.Health, prev.Health, prev.ReadAt)
		if h.StaleAt != 0 {
			r.Health, r.ID = h, prev.ID
		}
	}
	return rs
}

// HealthHistory returns the drive's health samples from the last days (0
// for all), at most maxPoints of them (evenly thinned), oldest first.
func (s *HealthService) HealthHistory(deviceID string, days, maxPoints int) []health.Sample {
	return s.hist.Get(deviceID, since(days), clampPoints(maxPoints))
}

// HealthTrends returns the drive's history from the last days (0 for all),
// merged down to at most maxPoints samples, with the wear forecast and what
// is getting worse, both from its whole history.
func (s *HealthService) HealthTrends(deviceID string, days, maxPoints int) health.Trends {
	kind, warning := s.tempLimitOf(deviceID)
	return s.hist.Trends(deviceID, time.Now(), health.TrendOptions{
		Since: since(days), MaxPoints: clampPoints(maxPoints),
		TempLimit: health.TempLimitFor(kind, warning, healthLimits(s.prefs.Get().Integration)),
	})
}

// tempLimitOf returns what the temperature limit of the drive with this ID
// depends on, from its last reading.
func (s *HealthService) tempLimitOf(id string) (drive.Kind, *int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rs := range [][]HealthReport{s.cache, slices.Collect(maps.Values(s.one)), slices.Collect(maps.Values(s.last))} {
		for i := range rs {
			if rs[i].ID == id && id != "" {
				return rs[i].Drive.Kind, rs[i].Health.TempWarning
			}
		}
	}
	return drive.KindUnknown, nil
}

// reports returns the cached reports, or reads the drives (once, however
// many callers wait) if the cache is stale or fresh is set.
func (s *HealthService) reports(fresh bool) []HealthReport {
	s.mu.Lock()
	if !fresh && s.cache != nil && time.Since(s.cachedAt) < healthCacheFor {
		out := slices.Clone(s.cache)
		s.mu.Unlock()
		return out
	}
	if ch := s.reading; ch != nil {
		s.mu.Unlock()
		<-ch
		s.mu.Lock()
		out := slices.Clone(s.cache)
		s.mu.Unlock()
		return out
	}
	ch := make(chan struct{})
	s.reading = ch
	s.mu.Unlock()

	out, timedOut := s.readWithDeadline()
	now := time.Now()
	s.record(now, out)
	for i := range out {
		out[i] = s.withHistory(out[i], now)
	}
	if out == nil {
		out = []HealthReport{}
	}

	s.mu.Lock()
	s.cache, s.reading = out, nil
	if !timedOut || len(out) > 0 {
		// A reading that timed out with nothing to show is not kept as
		// fresh: the next call reads again.
		s.cachedAt = now
	}
	s.mu.Unlock()
	close(ch)
	s.announce()
	return slices.Clone(out)
}

// readWithDeadline reads all drives, giving up after s.deadline whatever
// the reading does (finding the drives can block too): then the last
// reports stand, each drive marked as not answering, and timedOut is true.
func (s *HealthService) readWithDeadline() (reports []HealthReport, timedOut bool) {
	ctx, cancel := context.WithTimeout(context.Background(), healthReadTimeout)
	defer cancel()
	read := s.read
	if read == nil {
		read = s.readAll
	}
	ch := make(chan []HealthReport, 1)
	go func() { ch <- s.carryOver(read(ctx)) }()
	t := time.NewTimer(s.deadline)
	defer t.Stop()
	select {
	case out := <-ch:
		return out, false
	case <-t.C:
	}
	log.Printf("health: reading the drives did not end in %v; showing the last reading", s.deadline)
	s.mu.Lock()
	out := make([]HealthReport, 0, len(s.cache))
	for i := range s.cache {
		r := s.cache[i]
		if !slices.Contains(r.Health.Notes, notAnsweredNote) {
			r.Health.Notes = append(slices.Clone(r.Health.Notes), notAnsweredNote)
		}
		if r.Health.StaleAt == 0 {
			r.Health.StaleAt = cmp.Or(r.ReadAt, s.cachedAt.Unix())
		}
		out = append(out, r)
	}
	s.mu.Unlock()
	return out, true
}

// notAnsweredNote marks the reports of a reading that timed out.
const notAnsweredNote = "The drives did not answer in time: these figures are from the last reading."

// readAll reads every physical drive behind the listed volumes, in
// parallel.
func (s *HealthService) readAll(ctx context.Context) []HealthReport {
	var paths []string
	for _, v := range volumes.List() {
		if v.Available && !v.Network {
			paths = append(paths, v.Path)
		}
	}
	disks := s.discover(paths)
	smartctl := health.FindSmartctl()
	out := make([]HealthReport, len(disks))
	now := time.Now()
	var wg sync.WaitGroup
	for i := range disks {
		wg.Go(func() { out[i] = s.report(ctx, &disks[i], smartctl, now) })
	}
	wg.Wait()
	return out
}

// report reads one drive.
func (s *HealthService) report(ctx context.Context, d *health.Disk, smartctl string, now time.Time) HealthReport {
	read := s.readDisk
	if read == nil {
		read = s.reader.Read
	}
	h := read(ctx, d.Device, smartctl)
	info := d.Info
	if info.Kind == "" {
		info.Kind = drive.KindUnknown
	}
	return HealthReport{
		ID: h.ID, Device: d.Path, Volumes: slices.Clone(d.Volumes), Drive: info, Health: h,
		Elevated: elevate.IsElevated(), ReadAt: now.Unix(),
	}
}

// withHistory adds the history summary, recent samples and advice.
func (s *HealthService) withHistory(r HealthReport, now time.Time) HealthReport {
	r.Summary = s.hist.Summarize(r.ID, now)
	r.Recent = s.hist.Get(r.ID, 0, 0)
	if n := len(r.Recent); n > healthRecentSamples {
		r.Recent = r.Recent[n-healthRecentSamples:]
	}
	in := s.prefs.Get().Integration
	r.HistoryOn = in.HistoryMinutes > 0
	return s.judged(r, in)
}

// healthLimits are the user's health limits from the settings.
func healthLimits(in settings.Integration) health.Limits {
	l := in.Health
	return health.Limits{
		TempHDD: l.TempHDD, TempSSD: l.TempSSD, Wear: l.WearPercent,
		NewSectors: l.NewSectors, VerdictChange: l.VerdictChange,
	}
}

// adviceInput is what the advice and the verdict about r depend on.
func adviceInput(r *HealthReport, in settings.Integration) health.AdviceInput {
	return health.AdviceInput{
		Health: r.Health, Kind: r.Drive.Kind, OS: runtime.GOOS, Elevated: r.Elevated,
		Baseline: r.Summary.Baseline, Summary: r.Summary, Limits: healthLimits(in),
	}
}

// judged sets the advice and the verdict of r, with the limits now set:
// cached reports are judged again, so that a changed limit shows at once.
func (s *HealthService) judged(r HealthReport, in settings.Integration) HealthReport {
	ai := adviceInput(&r, in)
	r.Advice = health.Advise(ai)
	r.Verdict = health.Judge(ai)
	return r
}

// judgeAll is judged for each report.
func (s *HealthService) judgeAll(rs []HealthReport) []HealthReport {
	in := s.prefs.Get().Integration
	for i := range rs {
		rs[i] = s.judged(rs[i], in)
	}
	return rs
}

// record adds a history sample for each drive whose last one is old
// enough, if the history is on, and alerts about changes for the worse if
// health alerts are on.
//
// Stale figures (carried over from an earlier reading) are neither
// recorded nor alerted about. Readings of all drives and of one drive may
// run at once: the check whether a sample is due and its recording are one
// step, so that a drive is not sampled twice.
func (s *HealthService) record(now time.Time, rs []HealthReport) {
	s.recordMu.Lock()
	defer s.recordMu.Unlock()
	in := s.prefs.Get().Integration
	if in.HistoryMinutes > 0 {
		samples := map[string]health.Sample{}
		for i := range rs {
			r := &rs[i]
			if r.ID != "" && r.Health.HasData() && r.Health.StaleAt == 0 && s.hist.Due(r.ID, now, healthSampleEvery-time.Minute) {
				samples[r.ID] = health.SampleOf(&r.Health, now)
			}
		}
		if err := s.hist.Append(now, samples); err != nil {
			log.Printf("health history: %v", err)
		}
	}
	if !in.HealthAlerts || s.notify == nil {
		return
	}
	for i := range rs {
		r := &rs[i]
		if r.Health.StaleAt != 0 {
			continue
		}
		ai := adviceInput(r, in)
		ai.Baseline = s.hist.Summarize(r.ID, now).Baseline
		check := health.AlertInput{Kind: r.Drive.Kind, Limits: ai.Limits, Verdict: health.Judge(ai).Level}
		for _, a := range s.alerts.CheckWith(&r.Health, check, now) {
			body := a.Text
			if len(r.Volumes) > 0 {
				body += " (" + strings.Join(r.Volumes, ", ") + ")"
			}
			if err := s.notify.send("health:"+r.ID+":"+a.Kind, a.Title, body, ""); err != nil {
				log.Printf("health alert: %v", err)
			}
		}
	}
}
