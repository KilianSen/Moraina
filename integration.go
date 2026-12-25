package main

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/elevate"
	"moraina/internal/history"
	"moraina/internal/integrate"
	"moraina/internal/scan"
	"moraina/internal/settings"
	"moraina/internal/snapshot"
	"moraina/internal/volumes"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// EventLaunch asks the frontend to scan a folder or open a saved scan: a
// second launch with a path (the context menu entry, a file association),
// a drive picked in the tray menu or a low-space notification clicked.
const EventLaunch = "app:launch"

// LaunchRequest is what EventLaunch carries.
type LaunchRequest struct {
	// ScanPath is a folder to scan.
	ScanPath string `json:"scanPath,omitempty"`
	// OpenPath is a saved scan to open.
	OpenPath string `json:"openPath,omitempty"`
}

func init() {
	application.RegisterEvent[LaunchRequest](EventLaunch)
}

// appID is Moraina's reverse-DNS identifier.
const appID = "com.kiliansen.moraina"

// IntegrationService is the API for the system integration: the tray icon,
// disk history, low-space alerts, starting with the system and the context
// menu entry.
type IntegrationService struct {
	prefs *settings.Store
	// launch is the command line this instance was started with.
	launch launchArgs
	// launches holds what is to be shown before the frontend has loaded
	// (launches.go); shared with the DiskService.
	launches *launchQueue

	integOnce sync.Once
	integ     *integrate.Integrator

	hist   *history.Store
	alerts *history.Alerts
	notify notifier

	mu  sync.Mutex
	app *application.App
	win *application.WebviewWindow
	// maximise: the window started hidden but was maximised last time;
	// it is maximised when first shown.
	maximise bool
	tray     *trayIcon
	// lastRecorded is when history was last written, lastChecked when the
	// drives were last looked at.
	lastRecorded time.Time
	lastSampled  time.Time

	// trayMu serialises creating and removing the tray icon.
	trayMu sync.Mutex

	quitting atomic.Bool
	// wake makes the sampler re-read the settings; sampleNow makes it take
	// a sample at once.
	wake      chan struct{}
	sampleNow chan struct{}
}

// newIntegrationService creates the service. The history is loaded here;
// nothing runs until the application starts.
func newIntegrationService(prefs *settings.Store, launch launchArgs) *IntegrationService {
	s := &IntegrationService{
		prefs:     prefs,
		launch:    launch,
		wake:      make(chan struct{}, 1),
		sampleNow: make(chan struct{}, 1),
	}
	path, err := history.DefaultPath()
	if err != nil {
		log.Printf("history: no config folder, history is not saved: %v", err)
	}
	if s.hist, err = history.Open(path); err != nil {
		log.Printf("history: %v", err)
	}
	s.lastRecorded = s.hist.Last()
	alertsPath, _ := history.AlertsPath()
	s.alerts = history.OpenAlerts(alertsPath)
	return s
}

// integrator returns the platform integration for this executable.
func (s *IntegrationService) integrator() *integrate.Integrator {
	s.integOnce.Do(func() {
		// The AppImage, not its temporary mount: integration_platform.go.
		s.integ = integrate.New(integrate.App{Exe: integrationExe(), Name: "Moraina", ID: appID})
	})
	return s.integ
}

// singleInstanceID is the lock a second Moraina finds the first one by. An
// elevated instance has a lock of its own: it starts while the instance
// that relaunched it is still running (see RescanElevated), and Windows
// would not let a normal instance pass it arguments anyway (a normal
// launch reaches it through the hand-over pipe instead: handover_windows.go).
// A test run with its own config folder does not talk to the user's
// Moraina; its element starts with a letter, as D-Bus requires on Linux.
func singleInstanceID() string {
	return instanceID(elevate.IsElevated())
}

// instanceID is singleInstanceID of a normal (elevated: false) or an
// elevated instance.
func instanceID(elevated bool) string {
	id := appID
	if elevated {
		id += ".admin"
	}
	if d := os.Getenv(configdir.EnvOverride); d != "" {
		h := fnv.New64a()
		_, _ = h.Write([]byte(d))
		id += fmt.Sprintf(".c%x", h.Sum64())
	}
	return id
}

// singleInstance makes a second launch hand its arguments to this
// instance and exit. nil (no lock) where the lock cannot work, or another
// program holds it (Windows: lockSquatted), so that Moraina does not exit
// at start.
//
// What a second launch hands over is encrypted with a key derived from
// this user's secret in the config folder: on macOS the hand-over is a
// distributed notification any process of the session (sandboxed ones
// included) could post, to make Moraina scan or open what it likes.
func (s *IntegrationService) singleInstance() *application.SingleInstanceOptions {
	if serverMode || !singleInstanceUsable() {
		return nil
	}
	id := singleInstanceID()
	if lockSquatted(id) {
		log.Printf("the single instance lock is held by another program: running without it")
		return nil
	}
	opts := &application.SingleInstanceOptions{
		UniqueID:               id,
		OnSecondInstanceLaunch: s.secondInstance,
	}
	if key, ok := snapshot.DeriveKey("single-instance"); ok {
		opts.EncryptionKey = key
	}
	return opts
}

// secondInstance handles Moraina started again: a folder or saved scan on
// its command line is shown here; without one, the window comes to the
// front. A second autostart (--tray alone) changes nothing.
func (s *IntegrationService) secondInstance(data application.SecondInstanceData) {
	reqs, show := secondLaunch(data)
	if !show {
		return
	}
	s.showWindow()
	for _, r := range reqs {
		s.deliver(r)
	}
}

// secondLaunch reads a second instance's command line: what to show, each
// in a tab, and whether to show the window at all.
func secondLaunch(data application.SecondInstanceData) ([]LaunchRequest, bool) {
	args := data.Args
	if len(args) > 0 {
		args = args[1:] // the program
	}
	l := parseArgsIn(args, data.WorkingDir)
	reqs := launchRequests(l)
	return reqs, !l.tray || len(reqs) > 0
}

func (s *IntegrationService) emitLaunch(r LaunchRequest) {
	if app := application.Get(); app != nil {
		app.Event.Emit(EventLaunch, r)
	}
}

// windowStart says how the main window opens: hidden when started for the
// tray (--tray) with the tray icon on and shown, minimised with --tray
// otherwise.
func (s *IntegrationService) windowStart() (hidden, minimised bool) {
	if !s.launch.tray || s.launch.scanPath != "" || s.launch.openPath != "" {
		return false, false
	}
	if s.prefs.Get().Integration.Tray && trayUsable() {
		return true, false
	}
	return false, true
}

// attachWindow is called with the main window once it exists. maximise:
// the window is hidden but goes back maximised when shown.
func (s *IntegrationService) attachWindow(w *application.WebviewWindow, maximise bool) {
	s.mu.Lock()
	s.win, s.maximise = w, maximise
	s.mu.Unlock()
	// Closing the window keeps Moraina in the tray, if the settings say so.
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if s.quitting.Load() {
			return
		}
		v := s.prefs.Get().Integration
		if v.Tray && v.CloseToTray && trayUsable() {
			e.Cancel()
			w.Hide()
		}
	})
}

// showWindow shows the main window and brings it to the front.
func (s *IntegrationService) showWindow() {
	s.mu.Lock()
	w, maximise := s.win, s.maximise
	s.maximise = false
	s.mu.Unlock()
	if w == nil {
		return
	}
	if w.IsMinimised() {
		w.UnMinimise()
	}
	if maximise {
		w.Maximise()
	}
	w.Show().Focus()
}

// quit ends Moraina, also when closing to the tray.
func (s *IntegrationService) quit() {
	s.quitting.Store(true)
	if app := application.Get(); app != nil {
		app.Quit()
	}
}

// ServiceStartup starts the tray icon and the sampler as the settings say.
//
//nolint:unparam // the signature is fixed by application.ServiceStartup
func (s *IntegrationService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	app := application.Get()
	s.mu.Lock()
	s.app = app
	s.mu.Unlock()
	s.notify.onClick = func(path string) {
		s.showWindow()
		if path != "" {
			s.emitLaunch(LaunchRequest{ScanPath: path})
		}
	}
	app.Event.On(EventSettings, func(e *application.CustomEvent) {
		if v, ok := e.Data.(settings.Settings); ok {
			s.apply(v)
		}
	})
	// A finished scan adds a data point.
	app.Event.On(EventProgress, func(e *application.CustomEvent) {
		if p, ok := e.Data.(scan.Progress); ok && p.Done && p.Snapshot == nil {
			select {
			case s.sampleNow <- struct{}{}:
			default:
			}
		}
	})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		s.apply(s.prefs.Get())
		s.startToastActivator()
	})
	go s.sampler(ctx)
	// Running as administrator, take normal launches' hand-overs.
	s.startHandover()
	return nil
}

// ServiceShutdown stops closing to the tray, so the window can close.
// Wails removes the tray icon itself.
//
// It runs on the main thread, so it does not take trayMu: apply holds it
// while creating or removing the icon, which waits for the main thread.
// An icon apply creates meanwhile is not kept (see quitting).
//
//nolint:unparam // the signature is fixed by application.ServiceShutdown
func (s *IntegrationService) ServiceShutdown() error {
	s.quitting.Store(true)
	s.stopHandover()
	s.mu.Lock()
	s.tray = nil
	s.mu.Unlock()
	s.notify.shutdown()
	return nil
}

// apply makes the tray icon and the sampler follow the settings.
func (s *IntegrationService) apply(v settings.Settings) {
	s.trayMu.Lock()
	s.mu.Lock()
	app, t, w := s.app, s.tray, s.win
	s.mu.Unlock()
	switch {
	case v.Integration.Tray && t == nil && app != nil && !s.quitting.Load():
		// Created without holding s.mu: it waits for the main thread,
		// which may be waiting for s.mu (a tray click showing the window).
		t = newTrayIcon(app, s)
		s.mu.Lock()
		if !s.quitting.Load() { // else Wails removes it as the app quits
			s.tray = t
		}
		s.mu.Unlock()
	case !v.Integration.Tray && t != nil:
		s.mu.Lock()
		s.tray = nil
		s.mu.Unlock()
		t.destroy()
		// Without the tray a hidden window could not be reached again.
		if w != nil && !w.IsVisible() {
			s.showWindow()
		}
	}
	s.trayMu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Sampling periods.
const (
	// alertCheckEvery is how often the drives are checked for low space
	// when no history is recorded.
	alertCheckEvery = 15 * time.Minute
	// trayRefreshEvery is how often the tray menu's free space is updated.
	trayRefreshEvery = 5 * time.Minute
	// minSampleGap keeps finished scans from adding points too often.
	minSampleGap = time.Minute
)

// period returns how often the sampler looks at the drives, 0 for never,
// and how often history is recorded (0 for not at all).
func period(v settings.Integration) (every, record time.Duration) {
	record = time.Duration(v.HistoryMinutes) * time.Minute
	every = record
	if v.Alerts && (every == 0 || every > alertCheckEvery) {
		every = alertCheckEvery
	}
	if v.Tray && (every == 0 || every > trayRefreshEvery) {
		every = trayRefreshEvery
	}
	return every, record
}

// sampler looks at the drives periodically: it records their free space
// in the history, checks them for low space and updates the tray menu.
func (s *IntegrationService) sampler(ctx context.Context) {
	// The first look comes soon after the start, when the window is up.
	first := time.NewTimer(3 * time.Second)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
	}
	s.sample(time.Now(), false)
	for {
		v := s.prefs.Get().Integration
		every, _ := period(v)
		var (
			tick  <-chan time.Time
			timer *time.Timer
		)
		if every > 0 {
			s.mu.Lock()
			wait := max(time.Until(s.lastSampled.Add(every)), time.Second)
			s.mu.Unlock()
			timer = time.NewTimer(wait)
			tick = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
			// The settings changed: an interval may have; a new tray
			// wants its menu filled.
			s.sample(time.Now(), false)
		case <-s.sampleNow:
			s.mu.Lock()
			recent := time.Since(s.lastSampled) < minSampleGap
			s.mu.Unlock()
			if !recent {
				s.sample(time.Now(), true)
			}
		case <-tick:
			s.sample(time.Now(), false)
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// updateTray shows vols in the tray icon t, unless t was removed (or
// replaced) while the drives were listed, which can take seconds: trayMu
// keeps apply from removing it meanwhile.
func (s *IntegrationService) updateTray(t *trayIcon, vols []volumes.Volume, units settings.Units, in settings.Integration) {
	s.trayMu.Lock()
	defer s.trayMu.Unlock()
	s.mu.Lock()
	current := s.tray == t
	s.mu.Unlock()
	if current {
		t.update(vols, units, in)
	}
}

// sample looks at the drives once. History is recorded if it is on and
// due (or force, after a scan); alerts are checked if they are on.
func (s *IntegrationService) sample(now time.Time, force bool) {
	v := s.prefs.Get()
	in := v.Integration
	_, record := period(in)
	s.mu.Lock()
	t := s.tray
	due := record > 0 && (force || now.Sub(s.lastRecorded) >= record-time.Minute)
	s.mu.Unlock()
	if t == nil && !due && !in.Alerts {
		return
	}
	vols := volumes.List()
	s.mu.Lock()
	s.lastSampled = now
	if due {
		s.lastRecorded = now
	}
	s.mu.Unlock()
	if t != nil {
		s.updateTray(t, vols, v.Display.Units, in)
	}
	if due {
		rs := make([]history.Reading, 0, len(vols))
		for _, vol := range vols {
			if vol.Available && vol.Total > 0 {
				rs = append(rs, history.Reading{Path: vol.Path, Total: vol.Total, Free: vol.Free})
			}
		}
		if err := s.hist.Append(now, rs); err != nil {
			log.Printf("history: %v", err)
		}
	}
	if in.Alerts {
		for _, vol := range vols {
			if !vol.Available || vol.Total <= 0 {
				continue
			}
			if s.alerts.Check(vol.Path, vol.Total, vol.Free, thresholdFor(in, vol.Path), now) {
				s.alertLow(vol, v.Display.Units)
			}
		}
	}
}

// thresholdFor returns the low-space threshold of the drive at path.
func thresholdFor(in settings.Integration, path string) history.Threshold {
	for _, d := range in.Drives {
		if samePath(d.Path, path) {
			return history.Threshold{Percent: d.Percent, GB: d.GB, Off: d.Off}
		}
	}
	return history.Threshold{Percent: in.AlertPercent, GB: in.AlertGB}
}

// samePath compares drive paths as the platform does.
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// alertLow shows the low-space notification for vol.
func (s *IntegrationService) alertLow(vol volumes.Volume, units settings.Units) {
	pct := float64(vol.Free) / float64(vol.Total) * 100
	title := "Low disk space on " + driveName(vol)
	body := fmt.Sprintf("%s free of %s (%.0f%%). Click to see what takes up the space.",
		formatSize(vol.Free, units), formatSize(vol.Total, units), pct)
	if err := s.notify.send("low-space:"+vol.Path, title, body, vol.Path); err != nil {
		log.Printf("low-space alert for %s: %v", vol.Path, err)
	}
}

// IntegrationStatus describes the system integration for the settings.
type IntegrationStatus struct {
	// Autostart: Moraina starts when the user logs in.
	Autostart integrate.Status `json:"autostart"`
	// ContextMenu: "Scan with Moraina" in the file manager.
	ContextMenu integrate.Status `json:"contextMenu"`
	// Tray: this platform can show a tray (menu bar) icon.
	Tray bool `json:"tray"`
	// TrayAvailable: the desktop shows tray icons now (Linux needs a
	// StatusNotifierItem host); without, closing to the tray and starting
	// hidden in it are not honoured.
	TrayAvailable bool `json:"trayAvailable"`
	// TrayNote explains why the tray is not available.
	TrayNote string `json:"trayNote,omitempty"`
	// Elevated: running as administrator, when the per-user entries of
	// another account could be changed; they are not changed then.
	Elevated bool `json:"elevated"`
	// HistoryPath is the history file.
	HistoryPath string `json:"historyPath"`
}

// errElevatedIntegration refuses to change registrations as administrator.
// On Linux and macOS too: as root the entries would go to root's account,
// or (sudo keeping $HOME) be files owned by root in the user's.
var errElevatedIntegration = errors.New("Moraina runs as administrator (root): start it normally to change this, " + //nolint:staticcheck // ST1005: shown to the user, starts with the product name
	"so that the entry is made for your account")

// Status reports the state of the system integration.
func (s *IntegrationService) Status() IntegrationStatus {
	st := IntegrationStatus{Tray: runtime.GOOS != "android" && runtime.GOOS != "ios", Elevated: elevate.IsElevated()}
	if st.TrayAvailable = st.Tray && trayUsable(); st.Tray && !st.TrayAvailable {
		st.TrayNote = trayUnavailableNote()
	}
	var err error
	if st.Autostart, err = s.integrator().Autostart(); err != nil {
		log.Printf("autostart: %v", err)
	}
	if st.ContextMenu, err = s.integrator().ContextMenu(); err != nil {
		log.Printf("context menu: %v", err)
	}
	st.HistoryPath, _ = history.DefaultPath()
	return st
}

// SetAutostart adds or removes the entry that starts Moraina, minimised to
// the tray, when the user logs in. It returns the new status.
func (s *IntegrationService) SetAutostart(on bool) (IntegrationStatus, error) {
	if serverMode {
		return s.Status(), errServerMode
	}
	if elevate.IsElevated() {
		return s.Status(), errElevatedIntegration
	}
	err := s.integrator().SetAutostart(on)
	return s.Status(), err
}

// SetContextMenu adds or removes "Scan with Moraina" in the file manager's
// context menu. It returns the new status.
func (s *IntegrationService) SetContextMenu(on bool) (IntegrationStatus, error) {
	if serverMode {
		return s.Status(), errServerMode
	}
	if elevate.IsElevated() {
		return s.Status(), errElevatedIntegration
	}
	err := s.integrator().SetContextMenu(on)
	return s.Status(), err
}

// maxHistoryPoints caps the points one series returns.
const maxHistoryPoints = 2000

// History returns the free space samples of the drive at path from the
// last days (0 for all), at most maxPoints of them, evenly thinned.
func (s *IntegrationService) History(path string, days, maxPoints int) []history.Sample {
	return s.hist.Get(path, since(days), clampPoints(maxPoints))
}

// HistoryAll returns the samples of every drive, like History.
func (s *IntegrationService) HistoryAll(days, maxPoints int) []history.Series {
	return s.hist.All(since(days), clampPoints(maxPoints))
}

func since(days int) int64 {
	if days <= 0 {
		return 0
	}
	return time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
}

func clampPoints(n int) int {
	if n <= 0 || n > maxHistoryPoints {
		return maxHistoryPoints
	}
	return n
}

// TestAlert shows a sample low-space notification, so the user can see
// that notifications arrive (and allow them, on macOS).
func (s *IntegrationService) TestAlert() error {
	return s.notify.send("test", "Moraina notifications work",
		"This is how Moraina tells you that a drive runs low on space.", "")
}
