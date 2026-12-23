package main

import (
	"errors"
	"sync"
	"time"

	"diskvis/internal/scan"
	"diskvis/internal/settings"
	"diskvis/internal/watch"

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
}

// liveState is the DiskService's live refresh.
type liveState struct {
	mu     sync.Mutex
	scan   *scan.Scan // the scan the status is about
	live   *scan.Live
	status LiveStatus
	// epoch counts starts and stops: callbacks of a live refresh that
	// was stopped or replaced meanwhile find it changed and do nothing.
	epoch int
}

// LiveStatus returns whether the current scan is kept up to date.
func (s *DiskService) LiveStatus() LiveStatus {
	sc := s.current()
	l := &s.live
	l.mu.Lock()
	defer l.mu.Unlock()
	if sc == nil || l.scan != sc {
		gen := 0
		if sc != nil {
			gen = sc.Generation
		}
		return LiveStatus{Generation: gen}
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

// setLive records and emits the status of sc. Caller holds s.live.mu and
// has checked that sc is still l.scan.
func (s *DiskService) setLive(sc *scan.Scan, st LiveStatus) {
	l := &s.live
	st.Generation = sc.Generation
	l.status = st
	if app := application.Get(); app != nil {
		app.Event.Emit(EventLive, st)
	}
}

// startLive starts keeping sc up to date if the settings say so; reportProgress
// calls it when the scan finished. A stopped or saved scan is left alone.
func (s *DiskService) startLive(sc *scan.Scan) {
	l := &s.live
	l.mu.Lock()
	defer l.mu.Unlock()
	if s.current() != sc || l.scan == sc {
		return
	}
	s.stopLiveLocked()
	l.scan = sc
	if sc.Origin() != nil || sc.Progress().Cancelled {
		s.setLive(sc, LiveStatus{State: LiveNone})
		return
	}
	if !s.store().Get().Scan.Live {
		s.setLive(sc, LiveStatus{State: LiveOff})
		return
	}
	s.setLive(sc, LiveStatus{State: LiveStarting})
	go s.runLive(sc, l.epoch)
}

// runLive sets up the watch, which on Linux takes a while for a large
// tree, without holding s.live.mu.
func (s *DiskService) runLive(sc *scan.Scan, epoch int) {
	lv, err := sc.Live(scan.LiveOptions{
		OnChange: func(r scan.RefreshResult) { s.liveChanged(sc, epoch, r) },
		OnStop:   func(err error) { s.liveStopped(sc, epoch, err) },
	})
	l := &s.live
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.scan != sc || l.epoch != epoch {
		// Turned off, or another scan took over, while starting.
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
			s.setLive(sc, LiveStatus{State: LiveNone})
			return
		}
		s.setLive(sc, LiveStatus{State: LiveUnavailable, Reason: reason})
		return
	}
	l.live = lv
	s.setLive(sc, LiveStatus{State: LiveOn, Reason: lv.Note(), Version: sc.Version()})
}

func (s *DiskService) liveChanged(sc *scan.Scan, epoch int, r scan.RefreshResult) {
	l := &s.live
	l.mu.Lock()
	if l.scan == sc && l.epoch == epoch {
		st := l.status
		st.Version = r.Version
		st.Changed = time.Now().UnixMilli()
		s.setLive(sc, st)
	}
	l.mu.Unlock()
	app := application.Get()
	if app == nil {
		return
	}
	changed, removed := r.Changed, r.Removed
	if changed == nil {
		changed = []uint32{}
	}
	if removed == nil {
		removed = []uint32{}
	}
	app.Event.Emit(EventChanged, LiveChange{
		Generation: sc.Generation, Version: r.Version, Progress: sc.Progress(), Changed: changed, Removed: removed,
	})
}

func (s *DiskService) liveStopped(sc *scan.Scan, epoch int, err error) {
	l := &s.live
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.scan != sc || l.epoch != epoch {
		return
	}
	l.live = nil
	if err == nil {
		s.setLive(sc, LiveStatus{State: LiveNone}) // the scan was replaced
		return
	}
	s.setLive(sc, LiveStatus{State: LiveUnavailable, Reason: "Watching stopped: " + err.Error(), Version: sc.Version()})
}

// stopLiveLocked stops live refresh of the scan it is for, in the
// background: Stop waits for the callbacks, which take s.live.mu. Caller
// holds s.live.mu.
func (s *DiskService) stopLiveLocked() {
	l := &s.live
	l.epoch++
	if lv := l.live; lv != nil {
		go lv.Stop()
		l.live = nil
	}
}

// applyLive follows the live setting at once: settingsChanged calls it.
func (s *DiskService) applyLive(v settings.Settings) {
	sc := s.current()
	if sc == nil {
		return
	}
	l := &s.live
	l.mu.Lock()
	if l.scan != sc {
		l.mu.Unlock()
		return // still scanning: startLive reads the setting when it is done
	}
	state := l.status.State
	switch {
	case !v.Scan.Live && (state == LiveOn || state == LiveStarting || state == LiveUnavailable):
		s.stopLiveLocked()
		s.setLive(sc, LiveStatus{State: LiveOff, Version: sc.Version()})
		l.mu.Unlock()
	case v.Scan.Live && state == LiveOff:
		l.scan = nil // let startLive take it again
		l.mu.Unlock()
		s.startLive(sc)
	default:
		l.mu.Unlock()
	}
}
