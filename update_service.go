package main

import (
	"context"
	"errors"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/elevate"
	"moraina/internal/settings"
	"moraina/internal/update"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// updateRepo is the GitHub repository ("owner/name") updates come from. The
// release workflow sets it: -ldflags "-X main.updateRepo=$GITHUB_REPOSITORY"
// (UPDATE_REPO=owner/name wails3 build). Builds without it never look for
// updates, and neither do builds whose version is not a release version
// ("dev").
var updateRepo = ""

// EventUpdate is emitted with the new update.Status whenever it changes.
const EventUpdate = "update:status"

func init() {
	application.RegisterEvent[update.Status](EventUpdate)
}

// Update schedule.
const (
	// updateFirstCheck is how long after the start the first check waits,
	// so that it does not compete with the first scan.
	updateFirstCheck = 30 * time.Second
	// updateCheckEvery is how often Moraina looks for updates while it
	// runs.
	updateCheckEvery = 24 * time.Hour
)

// UpdateService is the API for updates: it checks GitHub's releases for a
// newer Moraina, downloads and verifies it (internal/update) and installs
// it when the user restarts Moraina.
type UpdateService struct {
	prefs *settings.Store
	disk  *DiskService
	integ *IntegrationService
	u     *update.Updater

	// wake tells the scheduler that the update mode changed.
	wake chan struct{}

	mu   sync.Mutex
	mode settings.UpdateMode
	// cancel stops the running check or download when Moraina quits.
	ctx    context.Context
	cancel context.CancelFunc
}

// updatesElevated reports whether Moraina runs as administrator, which
// leaves updates off. Tests that run elevated (CI runners do) replace it
// to go through the update itself.
var updatesElevated = elevate.IsElevated

// updateConfig sets up updates for a build of version from repo ("" for
// none): kept in the updates folder (updatesDir), verified with the
// built-in key.
func updateConfig(repo, version string) update.Config {
	dir, err := updatesDir()
	cfg := update.Config{
		Repo: repo, Current: version, Dir: dir, API: update.APIBase(),
		OS: runtime.GOOS, Arch: runtime.GOARCH, Key: update.BuiltinKey(),
		Disabled: updatesDisabled(repo, version, err),
	}
	if cfg.Disabled == "" {
		cfg.Install = update.DetectInstall()
		if old := oldUpdatesDir(); old != "" {
			go removeOldUpdates(old)
		}
	}
	return cfg
}

// updatesDir returns the folder downloaded updates are kept in: Moraina's
// in the user's cache folder (%LOCALAPPDATA%\Moraina\updates on Windows,
// ~/Library/Caches/Moraina/updates on macOS, ~/.cache/Moraina/updates on
// Linux), which does not roam with the profile (an installer can be large,
// and a roaming folder may be on a network share). With the config folder
// set ($MORAINA_CONFIG_DIR: tests, test runs) it is in that folder.
func updatesDir() (string, error) {
	if os.Getenv(configdir.EnvOverride) != "" {
		dir, err := configdir.Dir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "updates"), nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "Moraina", "updates"), nil
}

// oldUpdatesDir returns the folder versions before the cache folder kept
// updates in (the config folder's "updates", in the roaming profile on
// Windows), "" if updates are still kept there.
func oldUpdatesDir() string {
	if os.Getenv(configdir.EnvOverride) != "" {
		return ""
	}
	dir, err := configdir.Dir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "updates")
}

// removeOldUpdates removes the updates folder of earlier versions, if it is
// a real folder (not a link). Nothing in it is used any more.
func removeOldUpdates(dir string) {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("update: removing the old updates folder: %v", err)
	}
}

// newUpdateService creates the service.
func newUpdateService(prefs *settings.Store, disk *DiskService, integ *IntegrationService,
	cfg update.Config,
) *UpdateService {
	ctx, cancel := context.WithCancel(context.Background())
	s := &UpdateService{
		prefs: prefs, disk: disk, integ: integ, wake: make(chan struct{}, 1),
		mode: prefs.Get().Updates.Mode, ctx: ctx, cancel: cancel,
	}
	s.u = update.New(cfg)
	s.u.OnChange(func(st update.Status) {
		if app := application.Get(); app != nil {
			app.Event.Emit(EventUpdate, st)
		}
	})
	return s
}

// updatesDisabled says why this build does not update, "" if it does.
func updatesDisabled(repo, version string, dirErr error) string {
	_, verr := update.ParseVersion(version)
	switch {
	case serverMode:
		return "This is a server build: it does not look for updates."
	case verr != nil:
		return "This is a development build: it does not look for updates."
	case repo == "":
		return "This build was not made by Moraina's release workflow: it does not look for updates."
	case updatesElevated():
		return "Moraina runs as administrator: updates are left to Moraina started normally."
	case dirErr != nil:
		return "Moraina has no folder to keep updates in: " + dirErr.Error()
	}
	return ""
}

// ServiceStartup starts the scheduled checks.
//
//nolint:unparam // the signature is fixed by application.ServiceStartup
func (s *UpdateService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if s.u.Disabled() {
		return nil
	}
	if app := application.Get(); app != nil {
		app.Event.On(EventSettings, func(e *application.CustomEvent) {
			if v, ok := e.Data.(settings.Settings); ok {
				s.modeChanged(v.Updates.Mode)
			}
		})
	}
	go s.schedule(ctx)
	return nil
}

// ServiceShutdown stops a running check or download.
//
//nolint:unparam // the signature is fixed by application.ServiceShutdown
func (s *UpdateService) ServiceShutdown() error {
	s.cancel()
	return nil
}

// modeChanged wakes the scheduler when the update mode changed.
func (s *UpdateService) modeChanged(m settings.UpdateMode) {
	s.mu.Lock()
	changed := s.mode != m
	s.mode = m
	s.mu.Unlock()
	if changed {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// schedule checks for updates updateFirstCheck after the start and then
// every updateCheckEvery, as the update mode says. Switching to automatic
// updates downloads an update the last check found.
func (s *UpdateService) schedule(ctx context.Context) {
	next := time.Now().Add(updateFirstCheck)
	checked := false
	for {
		timer := time.NewTimer(max(time.Until(next), 0))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.wake:
		case <-timer.C:
		}
		timer.Stop()
		mode := s.prefs.Get().Updates.Mode
		if time.Now().Before(next) {
			// The mode changed before a check was due.
			if checked && mode == settings.UpdatesAuto {
				if st := s.u.Status(); st.State == update.StateAvailable && st.CanInstall && !st.Skipped {
					s.u.Download(s.ctx)
				}
			}
			continue
		}
		if mode != settings.UpdatesOff {
			s.u.Check(s.ctx, false, mode == settings.UpdatesAuto)
			checked = true
		}
		next = time.Now().Add(updateCheckEvery)
	}
}

// Status returns the state of updates.
func (s *UpdateService) Status() update.Status {
	return s.u.Status()
}

// CheckNow looks for an update now, whatever the update mode; in the
// automatic mode a new release is downloaded too.
func (s *UpdateService) CheckNow() update.Status {
	return s.u.Check(s.ctx, true, s.prefs.Get().Updates.Mode == settings.UpdatesAuto)
}

// Download downloads and verifies the update a check found, to install it
// with RestartToUpdate.
func (s *UpdateService) Download() update.Status {
	return s.u.Download(s.ctx)
}

// SkipVersion stops announcing version ("" to announce every version
// again).
func (s *UpdateService) SkipVersion(version string) update.Status {
	return s.u.Skip(version)
}

// RestartToUpdate installs the downloaded update and restarts Moraina with
// the open tabs, showing the tab of the scan of generation active (0 for
// none). It is refused while a scan, a search for duplicates or moving to
// the trash runs. On Windows, an installer that installs for all users
// asks for administrator rights once.
func (s *UpdateService) RestartToUpdate(active int) error {
	if updatesElevated() {
		return errors.New("Moraina runs as administrator: start it normally to update") //nolint:staticcheck // ST1005: shown to the user, starts with the product name
	}
	if reason := s.disk.busyReason(); reason != "" {
		return errors.New(reason)
	}
	args, _ := s.disk.tabArgs(active, false)
	if err := s.u.Apply(args); err != nil {
		log.Printf("update: %v", err)
		return err
	}
	// After this call has returned to the frontend.
	if s.integ != nil {
		go s.integ.quit()
	}
	return nil
}

// OpenReleasePage opens the latest release's page (its notes and
// downloads) in the browser.
func (s *UpdateService) OpenReleasePage() error {
	if serverMode {
		return errServerMode
	}
	page := s.u.Status().ReleaseURL
	if !releasePageOK(page) {
		return errors.New("no release page is known")
	}
	app := application.Get()
	if app == nil {
		return errors.New("the application is not running")
	}
	return app.Browser.OpenURL(page)
}

// releasePageOK accepts only GitHub pages (and a local fake release
// server's, for tests): the URL comes from GitHub's answer.
func releasePageOK(page string) bool {
	u, err := url.Parse(page)
	if err != nil {
		return false
	}
	if u.Scheme == "https" && u.Host == "github.com" && strings.HasPrefix(u.Path, "/") {
		return true
	}
	return update.APIBase() != update.DefaultAPI && strings.HasPrefix(page, update.APIBase()+"/")
}

// busyReason says what keeps Moraina from restarting now, "" if nothing
// does: a scan or a search for duplicates running, or items being moved to
// the trash.
func (s *DiskService) busyReason() string {
	if s.trashing.Load() > 0 {
		return "Wait until the items are moved to the " + trashName() + ", then restart."
	}
	for _, t := range s.allScans() {
		if !idle(t.sc) {
			return "Wait for the scan to finish (or stop it), then restart."
		}
		t.dupes.mu.Lock()
		running := t.dupes.cancel != nil
		t.dupes.mu.Unlock()
		if running {
			return "Wait for the search for duplicates to finish (or stop it), then restart."
		}
	}
	return ""
}

// trashName is what the platform calls its trash.
func trashName() string {
	if runtime.GOOS == "windows" {
		return "Recycle Bin"
	}
	return "Trash"
}
