package main

import (
	"errors"
	"sync"
	"time"

	"moraina/internal/scan"
	"moraina/internal/settings"
	"moraina/internal/watch"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Live refresh: after a scan finished, the folder is watched and the tree
// patched as files change on disk (internal/scan/refresh.go). The frontend
// shows the state in the status bar and refetches its views on
// EventChanged.

const (
	// EventLive is emitted with the LiveStatus whenever it changes.
	EventLive = "scan:live"
	// EventChanged is emitted with a LiveChange after a live refresh
	// changed the tree.
	EventChanged = "scan:changed"
)

func init() {
	application.RegisterEvent[LiveStatus](EventLive)
	application.RegisterEvent[LiveChange](EventChanged)
}

// LiveState is whether the shown scan is kept up to date.
type LiveState string

// The live states.
const (
	// LiveNone: nothing to keep up to date (scanning, a saved scan, a
	// stopped scan).
	LiveNone LiveState = ""
	// LiveStarting: setting up the watch (on Linux, one per folder).
	LiveStarting LiveState = "starting"
	// LiveOn: changes on disk are applied as they happen.
	LiveOn LiveState = "on"
	// LiveOff: turned off in the settings.
	LiveOff LiveState = "off"
	// LiveUnavailable: the folder cannot be watched; Reason says why.
	LiveUnavailable LiveState = "unavailable"
	// LiveStopped: the user stopped watching (to eject the drive or
	// rename the folder); a rescan watches again.
	LiveStopped LiveState = "stopped"
)

// LiveStatus tells whether the scan of Generation is kept up to date.
type LiveStatus struct {
	Generation int       `json:"generation"`
	State      LiveState `json:"state"`
	// Reason says why live refresh is unavailable, or what to know about
	// it while on (a network folder may not report every change).
	Reason string `json:"reason,omitempty"`
	// Version counts the refreshes that changed the tree.
	Version uint64 `json:"version"`
	// Changed is when the tree last changed, unix ms; 0 if never.
	Changed int64 `json:"changed"`
}

// LiveChange describes a live refresh that changed the tree.
type LiveChange struct {
	Generation int    `json:"generation"`
	Version    uint64 `json:"version"`
	// Progress has the new totals.
	Progress scan.Progress `json:"progress"`
	// Changed lists nodes that are new or changed and the folders above
	// them, for a short highlight; Removed the nodes that are gone.
	// Both are capped.
	Changed []uint32 `json:"changed"`
	Removed []uint32 `json:"removed"`
	// Moved maps removed nodes to the nodes they became (a renamed or
	// moved file or folder, and the folders inside a renamed folder): the
	// view moves its expanded folders and selection over to them.
	Moved []scan.Moved `json:"moved"`
}

// liveState is an open scan's live refresh.
type liveState struct {
	mu sync.Mutex
	// started: startLive took the scan (it has finished).
	started bool
	live    *scan.Live
	status  LiveStatus
	// epoch counts starts and stops: callbacks of a live refresh that
	// was stopped or replaced meanwhile find it changed and do nothing.
	epoch int
}

// LiveStatus returns whether the scan of generation is kept up to date.
func (s *DiskService) LiveStatus(generation int) LiveStatus {
	t, err := s.tabFor(generation)
	if err != nil {
		return LiveStatus{Generation: generation}
	}
	l := &t.live
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.started {
		return LiveStatus{Generation: generation}
	}
	return l.status
}

// Nearest returns id if its node is still in the tree of the scan of the
// given generation, else the nearest folder above it that is: after a
// live refresh removed the folder a view shows, it shows that one.
func (s *DiskService) Nearest(generation int, id uint32) (uint32, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return 0, err
	}
	return sc.Tree.Nearest(id), nil
}

// setLive records and emits the status of t. Caller holds t.live.mu.
func setLive(t *openScan, st LiveStatus) {
	st.Generation = t.sc.Generation
	t.live.status = st
	if app := application.Get(); app != nil {
		app.Event.Emit(EventLive, st)
	}
}

// startLive starts keeping t up to date if the settings say so;
// reportProgress calls it when the scan finished. A stopped or saved scan
// is left alone.
func (s *DiskService) startLive(t *openScan) {
	t.live.mu.Lock()
	defer t.live.mu.Unlock()
	s.startLiveLocked(t)
}

// startLiveLocked is startLive for a caller that holds t.live.mu.
func (s *DiskService) startLiveLocked(t *openScan) {
	sc := t.sc
	l := &t.live
	if t.closed() || l.started {
		return
	}
	l.started = true
	stopLiveLocked(t)
	if sc.Origin() != nil || sc.Progress().Cancelled {
		setLive(t, LiveStatus{State: LiveNone})
		return
	}
	if !s.store().Get().Scan.Live {
		setLive(t, LiveStatus{State: LiveOff})
		return
	}
	setLive(t, LiveStatus{State: LiveStarting})
	go runLive(t, l.epoch)
}

// runLive sets up the watch, which on Linux takes a while for a large
// tree, without holding t.live.mu.
func runLive(t *openScan, epoch int) {
	sc := t.sc
	// A finished scan becomes idle once its last listing calls returned;
	// before that Live refuses with ErrScanning.
	select {
	case <-sc.Idle():
	case <-t.ctx.Done():
		return
	}
	lv, err := sc.Live(scan.LiveOptions{
		OnChange: func(r scan.RefreshResult) { liveChanged(t, epoch, r) },
		OnStop:   func(err error) { liveStopped(t, epoch, err) },
	})
	l := &t.live
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.epoch != epoch || t.closed() {
		// Turned off, or the scan was closed, while starting.
		if err == nil {
			go lv.Stop()
		}
		return
	}
	if err != nil {
		reason, ok := watch.IsUnavailable(err)
		if !ok {
			reason = err.Error()
		}
		if errors.Is(err, scan.ErrNotLive) || errors.Is(err, scan.ErrScanning) {
			setLive(t, LiveStatus{State: LiveNone})
			return
		}
		setLive(t, LiveStatus{State: LiveUnavailable, Reason: reason})
		return
	}
	l.live = lv
	setLive(t, LiveStatus{State: LiveOn, Reason: lv.Note(), Version: sc.Version()})
}

func liveChanged(t *openScan, epoch int, r scan.RefreshResult) {
	sc := t.sc
	l := &t.live
	l.mu.Lock()
	current := l.epoch == epoch && !t.closed()
	if current {
		st := l.status
		st.Version = r.Version
		st.Changed = time.Now().UnixMilli()
		setLive(t, st)
	}
	l.mu.Unlock()
	app := application.Get()
	if app == nil || !current {
		return // nobody shows a scan that was closed, replaced or stopped
	}
	changed, removed := r.Changed, r.Removed
	if changed == nil {
		changed = []uint32{}
	}
	if removed == nil {
		removed = []uint32{}
	}
	moved := r.Moved
	if moved == nil {
		moved = []scan.Moved{}
	}
	app.Event.Emit(EventChanged, LiveChange{
		Generation: sc.Generation, Version: r.Version, Progress: sc.Progress(), Changed: changed, Removed: removed, Moved: moved,
	})
}

func liveStopped(t *openScan, epoch int, err error) {
	l := &t.live
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.epoch != epoch {
		return
	}
	l.live = nil
	if err == nil {
		setLive(t, LiveStatus{State: LiveNone}) // the scan was closed
		return
	}
	reason := "Watching stopped: " + err.Error()
	if errors.Is(err, watch.ErrDriveRemoved) {
		reason = "The drive was removed"
	}
	setLive(t, LiveStatus{State: LiveUnavailable, Reason: reason, Version: t.sc.Version()})
}

// stopLiveLocked stops live refresh of t, in the background: Stop waits
// for the callbacks, which take t.live.mu. Caller holds t.live.mu.
func stopLiveLocked(t *openScan) {
	l := &t.live
	l.epoch++
	if lv := l.live; lv != nil {
		go lv.Stop()
		l.live = nil
	}
}

// stopLive stops live refresh of a scan that is being closed.
func (s *DiskService) stopLive(t *openScan) {
	t.live.mu.Lock()
	stopLiveLocked(t)
	t.live.mu.Unlock()
}

// StopWatching stops live refresh of the scan of generation until it is
// scanned again (the Live indicator's menu): the folder is no longer held
// open, so a drive can be ejected and the folder renamed.
func (s *DiskService) StopWatching(generation int) error {
	t, err := s.tabFor(generation)
	if err != nil {
		return err
	}
	l := &t.live
	l.mu.Lock()
	defer l.mu.Unlock()
	// Only while watching (or trying to): a saved or stopped scan has
	// nothing to let go of.
	if st := l.status.State; l.started && (st == LiveOn || st == LiveStarting || st == LiveUnavailable) {
		stopLiveLocked(t)
		setLive(t, LiveStatus{State: LiveStopped, Version: t.sc.Version()})
	}
	return nil
}

// applyLive follows the live setting at once: settingsChanged calls it.
func (s *DiskService) applyLive(v settings.Settings) {
	for _, t := range s.allScans() {
		s.applyLiveTo(t, v)
	}
}

func (s *DiskService) applyLiveTo(t *openScan, v settings.Settings) {
	l := &t.live
	l.mu.Lock()
	if !l.started {
		l.mu.Unlock()
		return // still scanning: startLive reads the setting when it is done
	}
	state := l.status.State
	switch {
	case !v.Scan.Live && (state == LiveOn || state == LiveStarting || state == LiveUnavailable || state == LiveStopped):
		stopLiveLocked(t)
		setLive(t, LiveStatus{State: LiveOff, Version: t.sc.Version()})
		l.mu.Unlock()
	case v.Scan.Live && state == LiveOff:
		// Started again without letting go of l.mu, so that nothing
		// finds it not started meanwhile (and takes it for scanning).
		l.started = false
		s.startLiveLocked(t)
		l.mu.Unlock()
	default:
		l.mu.Unlock()
	}
}
