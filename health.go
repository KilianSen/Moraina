package main

import (
	"context"
	"errors"
	"log"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"diskvis/internal/diskmap"
	"diskvis/internal/drive"
	"diskvis/internal/elevate"
	"diskvis/internal/health"
	"diskvis/internal/settings"
	"diskvis/internal/volumes"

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
	// look waits, so that it does not compete with the first scan.
	healthFirstLook = 2 * time.Minute
	// healthReadTimeout bounds reading all drives.
	healthReadTimeout = health.NativeTimeout + health.SmartctlTimeout + 5*time.Second
	// healthRecentSamples is how many samples a report carries.
	healthRecentSamples = 20
)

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

	wake chan struct{}
	// read replaces reading the drives in tests.
	read func(ctx context.Context) []HealthReport
}

// newHealthService creates the service; notify is shared with the
// integration service (one notifications service per app).
func newHealthService(prefs *settings.Store, notify *notifier) *HealthService {
	s := &HealthService{prefs: prefs, notify: notify, wake: make(chan struct{}, 1)}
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
//
//nolint:unparam // the signature is fixed by application.ServiceStartup
func (s *HealthService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if app := application.Get(); app != nil {
		app.Event.On(EventSettings, func(*application.CustomEvent) {
			select {
			case s.wake <- struct{}{}:
			default:
			}
		})
	}
	go s.sampler(ctx)
	return nil
}

// sampleOn reports whether the background sampler has anything to do.
func sampleOn(in settings.Integration) bool {
	return in.HistoryMinutes > 0 || in.HealthAlerts
}

// sampler looks at the drives every healthSampleEvery while the history or
// health alerts are on.
func (s *HealthService) sampler(ctx context.Context) {
	timer := time.NewTimer(healthFirstLook)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
			// The settings changed: health alerts may have been turned on.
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
		if sampleOn(s.prefs.Get().Integration) {
			s.reports(true)
		}
		timer.Reset(healthSampleEvery)
	}
}

// DrivesHealth returns the health of every physical drive behind the
// listed volumes, each drive once with its volumes. A reading less than a
// minute old is reused.
func (s *HealthService) DrivesHealth() []HealthReport {
	return s.reports(false)
}

// RefreshHealth reads the drives again, like DrivesHealth without the
// cache.
func (s *HealthService) RefreshHealth() []HealthReport {
	return s.reports(true)
}

// errNoDrive is returned for a path on no physical drive DiskVis can ask.
var errNoDrive = errors.New("this folder is not on a local drive whose health can be read")

// DriveHealth returns the health of the drive the path is on.
func (s *HealthService) DriveHealth(path string) (HealthReport, error) {
	if v, ok := volumeOf(path); ok {
		rs := s.reports(false)
		for i := range rs {
			if slices.ContainsFunc(rs[i].Volumes, func(p string) bool { return samePath(p, v.Path) }) {
				return rs[i], nil
			}
		}
		if v.Network {
			return HealthReport{}, errNoDrive
		}
	}
	// Not on a listed volume (or its drive was not found): ask directly.
	disks := health.Discover([]string{path})
	if len(disks) == 0 {
		return HealthReport{}, errNoDrive
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthReadTimeout)
	defer cancel()
	r := s.report(ctx, &disks[0], health.FindSmartctl(), time.Now())
	s.record(time.Now(), []HealthReport{r})
	return s.withHistory(r, time.Now()), nil
}

// HealthHistory returns the drive's health samples from the last days (0
// for all), at most maxPoints of them (evenly thinned), oldest first.
func (s *HealthService) HealthHistory(deviceID string, days, maxPoints int) []health.Sample {
	return s.hist.Get(deviceID, since(days), clampPoints(maxPoints))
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

	ctx, cancel := context.WithTimeout(context.Background(), healthReadTimeout)
	read := s.read
	if read == nil {
		read = s.readAll
	}
	out := read(ctx)
	cancel()
	now := time.Now()
	s.record(now, out)
	for i := range out {
		out[i] = s.withHistory(out[i], now)
	}
	if out == nil {
		out = []HealthReport{}
	}

	s.mu.Lock()
	s.cache, s.cachedAt, s.reading = out, now, nil
	s.mu.Unlock()
	close(ch)
	return slices.Clone(out)
}

// readAll reads every physical drive behind the listed volumes, in
// parallel.
func (s *HealthService) readAll(ctx context.Context) []HealthReport {
	var paths []string
	for _, v := range volumes.List() {
		if v.Available && !v.Network {
			paths = append(paths, v.Path)
		}
	}
	disks := health.Discover(paths)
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
	h := health.Read(ctx, d.Device, smartctl)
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
	r.HistoryOn = s.prefs.Get().Integration.HistoryMinutes > 0
	r.Advice = health.Advise(health.AdviceInput{
		Health: r.Health, Kind: r.Drive.Kind, OS: runtime.GOOS, Elevated: r.Elevated,
		Baseline: r.Summary.Baseline, Summary: r.Summary,
	})
	return r
}

// record adds a history sample for each drive whose last one is old
// enough, if the history is on, and alerts about changes for the worse if
// health alerts are on.
func (s *HealthService) record(now time.Time, rs []HealthReport) {
	in := s.prefs.Get().Integration
	if in.HistoryMinutes > 0 {
		samples := map[string]health.Sample{}
		for i := range rs {
			r := &rs[i]
			if r.ID != "" && r.Health.HasData() && s.hist.Due(r.ID, now, healthSampleEvery-time.Minute) {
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
		for _, a := range s.alerts.Check(&r.Health, now) {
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
