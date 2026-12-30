package update

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// State is where the updater stands.
type State string

// The states.
const (
	// StateDisabled: this build does not update (a development build, no
	// repository, running as administrator).
	StateDisabled State = "disabled"
	// StateIdle: not checked yet.
	StateIdle        State = "idle"
	StateChecking    State = "checking"
	StateUpToDate    State = "upToDate"
	StateAvailable   State = "available"
	StateDownloading State = "downloading"
	// StateReady: the update is downloaded and verified; it is installed
	// when Moraina restarts.
	StateReady State = "ready"
	StateError State = "error"
	// StateUnavailable: GitHub shows no release to Moraina, which does not
	// sign in: the repository is private, or has no release yet. Checks go
	// on at the usual pace, so that updates arrive once releases can be
	// seen.
	StateUnavailable State = "unavailable"
)

// Status is what the settings and the update notice show.
type Status struct {
	State State `json:"state"`
	// Current is this build's version.
	Current string `json:"current"`
	// Latest is the newest release's version, "" if not known.
	Latest string `json:"latest"`
	// ReleaseURL is the release's page (its notes and downloads), or the
	// releases page if no release is known.
	ReleaseURL string `json:"releaseUrl"`
	// PublishedAt is when the latest release was published (Unix ms, 0 if
	// not known).
	PublishedAt int64 `json:"publishedAt"`
	// LastCheck is when GitHub was last asked (Unix ms, 0 for never).
	LastCheck int64 `json:"lastCheck"`
	// Error says why the last check or download failed.
	Error string `json:"error,omitempty"`
	// CanInstall: Moraina can install this update itself. Otherwise Note
	// says why, and the user downloads it from ReleaseURL.
	CanInstall bool   `json:"canInstall"`
	Note       string `json:"note,omitempty"`
	// Kind is how this copy was installed.
	Kind Kind `json:"kind"`
	// Skipped: the user chose to skip Latest.
	Skipped bool `json:"skipped"`
	// Downloaded and Total are the bytes of the running download.
	Downloaded int64 `json:"downloaded"`
	Total      int64 `json:"total"`
}

// Install describes this copy of Moraina.
type Install struct {
	Kind Kind
	// Path is what an update replaces: the exe (portable), the install
	// folder (installer), the .app bundle or the AppImage.
	Path string
	// Exe is the running executable.
	Exe string
	// Unwritable says why Path cannot be replaced, nil if it can.
	Unwritable error
}

// noteError is an Install.Unwritable that is the whole note shown with
// the update (it says what to do instead).
type noteError string

func (n noteError) Error() string { return string(n) }

// Config sets up an Updater.
type Config struct {
	// Repo is the GitHub repository, "owner/name".
	Repo string
	// Current is this build's version.
	Current string
	// Dir keeps the state and the downloads.
	Dir string
	// API is the GitHub API (DefaultAPI).
	API     string
	OS      string
	Arch    string
	Install Install
	// Key verifies the releases' checksums; nil while none is built in
	// (then updates are only announced).
	Key ed25519.PublicKey
	// Disabled, if not "", turns updates off and says why.
	Disabled string
	HTTP     *http.Client
	// Start starts a program (the updated Moraina, the installer helper)
	// without waiting for it; tests replace it.
	Start func(path string, args []string) error
	Now   func() time.Time
}

// Staged is a downloaded, verified update waiting to be installed.
type Staged struct {
	Version string `json:"version"`
	Kind    Kind   `json:"kind"`
	// Path is the downloaded file.
	Path string `json:"path"`
	// SHA256 is its checksum (hex) from the signed SHA256SUMS, for
	// information only: installing verifies the file against the signed
	// checksums kept beside it (see staged.go), not against the state file.
	SHA256 string `json:"sha256"`
}

// persisted is the state file.
type persisted struct {
	// LastCheck is when GitHub was last asked (Unix seconds).
	LastCheck int64 `json:"lastCheck"`
	// ETag and Release are GitHub's last answer, reused when it answers
	// "not modified".
	ETag    string   `json:"etag,omitempty"`
	Release *Release `json:"release,omitempty"`
	// Skipped is the version the user chose to skip.
	Skipped string `json:"skipped,omitempty"`
	// RetryAfter (Unix seconds): GitHub's rate limit; scheduled checks
	// wait for it.
	RetryAfter int64   `json:"retryAfter,omitempty"`
	Staged     *Staged `json:"staged,omitempty"`
	// Cleanup lists what the last update left behind (the replaced exe or
	// bundle), removed at the next start.
	Cleanup []string `json:"cleanup,omitempty"`
}

// stateFile is the state's name in Dir.
const stateFile = "state.json"

// Updater checks for, downloads and installs updates. It is safe for
// concurrent use; checks and downloads run one at a time.
type Updater struct {
	cfg Config
	// work serializes checks, downloads and installing.
	work sync.Mutex

	mu       sync.Mutex
	st       persisted
	status   Status
	onChange func(Status)
}

// New creates the updater and loads its state. What an earlier update left
// behind is removed, and so is a staged update that is not newer than this
// build (it was installed).
func New(cfg Config) *Updater {
	if cfg.API == "" {
		cfg.API = DefaultAPI
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Start == nil {
		cfg.Start = startProcess
	}
	u := &Updater{cfg: cfg}
	u.status = Status{State: StateIdle, Current: cfg.Current, Kind: cfg.Install.Kind, ReleaseURL: u.releasesPage()}
	if cfg.Disabled != "" {
		u.status.State, u.status.Note = StateDisabled, cfg.Disabled
		return u
	}
	u.load()
	u.cleanup()
	u.mu.Lock()
	if r := u.st.Release; r != nil {
		// What the last check found, until this run checks again.
		u.describeLocked(r)
	}
	u.mu.Unlock()
	return u
}

// OnChange sets a function called with the new status whenever it
// changes. It must not call back into the updater.
func (u *Updater) OnChange(fn func(Status)) {
	u.mu.Lock()
	u.onChange = fn
	u.mu.Unlock()
}

// Status returns the current status.
func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

// Disabled reports whether this build does not update.
func (u *Updater) Disabled() bool { return u.cfg.Disabled != "" }

// LastCheck returns when GitHub was last asked, and until when the rate
// limit holds further scheduled checks off.
func (u *Updater) LastCheck() (last, retryAfter time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.st.LastCheck > 0 {
		last = time.Unix(u.st.LastCheck, 0)
	}
	if u.st.RetryAfter > 0 {
		retryAfter = time.Unix(u.st.RetryAfter, 0)
	}
	return last, retryAfter
}

// releasesPage is the repository's latest release page.
func (u *Updater) releasesPage() string {
	if u.cfg.Repo == "" {
		return ""
	}
	return "https://github.com/" + u.cfg.Repo + "/releases/latest"
}

// set changes the status with fn and tells onChange.
func (u *Updater) set(fn func(*Status)) Status {
	u.mu.Lock()
	fn(&u.status)
	st, cb := u.status, u.onChange
	u.mu.Unlock()
	if cb != nil {
		cb(st)
	}
	return st
}

// newerLocked reports whether version v is newer than this build.
func (u *Updater) newerLocked(v string) bool {
	latest, err := ParseVersion(v)
	if err != nil {
		return false
	}
	cur, err := ParseVersion(u.cfg.Current)
	return err == nil && latest.Newer(cur)
}

// Check asks GitHub for the latest release. If it is newer and download
// is set, it is downloaded and staged when Moraina can install it. A
// scheduled check (manual false) does nothing while GitHub's rate limit
// holds.
func (u *Updater) Check(ctx context.Context, manual, download bool) Status {
	if u.Disabled() {
		return u.Status()
	}
	u.work.Lock()
	defer u.work.Unlock()
	u.mu.Lock()
	limited := u.st.RetryAfter > 0 && u.cfg.Now().Before(time.Unix(u.st.RetryAfter, 0))
	etag := u.st.ETag
	if u.st.Release == nil {
		etag = ""
	}
	u.mu.Unlock()
	if limited && !manual {
		return u.Status()
	}

	prev := u.set(func(s *Status) { s.State, s.Error = StateChecking, "" })
	client := &Client{Base: u.cfg.API, Repo: u.cfg.Repo, UserAgent: u.userAgent(), HTTP: u.cfg.HTTP}
	rel, newTag, err := client.Latest(ctx, etag)
	now := u.cfg.Now()
	u.mu.Lock()
	var rl *RateLimitError
	switch {
	case errors.Is(err, ErrNotModified):
		rel, err = u.st.Release, nil
	case errors.As(err, &rl):
		u.st.RetryAfter = rl.Reset.Unix()
	case err == nil:
		u.st.ETag, u.st.Release = newTag, rel
	}
	if err == nil || errors.Is(err, ErrNoRelease) {
		u.st.LastCheck, u.st.RetryAfter = now.Unix(), 0
	}
	u.saveLocked()
	u.mu.Unlock()

	if errors.Is(err, ErrNoRelease) {
		return u.set(func(s *Status) {
			s.State, s.LastCheck, s.Latest, s.CanInstall = StateUnavailable, now.UnixMilli(), "", false
			s.Note = noReleaseNote
		})
	}
	if err != nil {
		if ctx.Err() != nil {
			return u.set(func(s *Status) { *s = prev })
		}
		return u.set(func(s *Status) { s.State, s.Error = StateError, err.Error() })
	}
	st := u.describe(rel)
	if st.State == StateAvailable && st.CanInstall && download && !st.Skipped {
		return u.download(ctx, rel)
	}
	return st
}

// noReleaseNote explains StateUnavailable.
const noReleaseNote = "Updates are unavailable: GitHub shows no published release of Moraina " +
	"(the repository is private, or nothing was released yet). Moraina keeps checking once a day."

// describe sets the status from rel and returns it.
func (u *Updater) describe(rel *Release) Status {
	u.mu.Lock()
	u.describeLocked(rel)
	st, cb := u.status, u.onChange
	u.mu.Unlock()
	if cb != nil {
		cb(st)
	}
	return st
}

// describeLocked sets the status from rel. Caller holds u.mu.
func (u *Updater) describeLocked(rel *Release) {
	s := &u.status
	s.Error, s.Downloaded, s.Total = "", 0, 0
	if u.st.LastCheck > 0 {
		s.LastCheck = u.st.LastCheck * 1000
	}
	v, err := rel.Version()
	if err != nil || rel.Draft || rel.Prerelease {
		s.State, s.Latest = StateUpToDate, ""
		return
	}
	s.Latest = v.String()
	s.ReleaseURL = rel.HTMLURL
	if s.ReleaseURL == "" {
		s.ReleaseURL = u.releasesPage()
	}
	s.PublishedAt = 0
	if !rel.PublishedAt.IsZero() {
		s.PublishedAt = rel.PublishedAt.UnixMilli()
	}
	s.Skipped = u.st.Skipped == s.Latest
	if !u.newerLocked(s.Latest) {
		s.State, s.CanInstall, s.Note = StateUpToDate, false, ""
		return
	}
	s.CanInstall, s.Note = u.canInstall(rel)
	if st := u.st.Staged; st != nil && st.Version == s.Latest && s.CanInstall {
		s.State = StateReady
		return
	}
	s.State = StateAvailable
}

// canInstall reports whether Moraina can install rel itself, and if not,
// why.
func (u *Updater) canInstall(rel *Release) (bool, string) {
	in := u.cfg.Install
	switch {
	case in.Kind == KindPackage && u.cfg.OS == "linux":
		return false, "Moraina was installed with a package manager: update it there, or download the new version."
	case !in.Kind.Installs():
		return false, "Moraina cannot update this copy itself: download the new version."
	}
	if _, ok := SelectAsset(rel, u.target()); !ok {
		return false, "This release has no download for this computer that Moraina can install itself."
	}
	if u.cfg.Key == nil {
		return false, "This build cannot verify updates yet, so it does not install them: download the new version."
	}
	if _, ok := rel.Asset(SigName); !ok {
		return false, "This release is not signed, so Moraina does not install it: download it instead."
	}
	if _, ok := rel.Asset(SumsName); !ok {
		return false, "This release has no checksums, so Moraina does not install it: download it instead."
	}
	if note, ok := errors.AsType[noteError](in.Unwritable); ok {
		return false, string(note)
	}
	if in.Unwritable != nil {
		return false, "Moraina cannot replace itself where it is installed (" + in.Unwritable.Error() + "): download the new version."
	}
	return true, ""
}

func (u *Updater) target() Target {
	return Target{OS: u.cfg.OS, Arch: u.cfg.Arch, Kind: u.cfg.Install.Kind}
}

func (u *Updater) userAgent() string {
	return "Moraina/" + u.cfg.Current
}

// Download downloads and stages the latest release, after a check found
// it (for the notify mode, where checks do not download).
func (u *Updater) Download(ctx context.Context) Status {
	if u.Disabled() {
		return u.Status()
	}
	u.work.Lock()
	defer u.work.Unlock()
	u.mu.Lock()
	rel := u.st.Release
	u.mu.Unlock()
	if rel == nil {
		return u.set(func(s *Status) { s.State, s.Error = StateError, "check for updates first" })
	}
	st := u.describe(rel)
	if st.State != StateAvailable || !st.CanInstall {
		return st
	}
	return u.download(ctx, rel)
}

// download fetches the checksums, their signature and the file for this
// install, verifies them and stages the file. Caller holds u.work.
func (u *Updater) download(ctx context.Context, rel *Release) Status {
	asset, _ := SelectAsset(rel, u.target())
	v, _ := rel.Version()
	u.set(func(s *Status) {
		s.State, s.Error, s.Downloaded, s.Total = StateDownloading, "", 0, asset.Size
	})
	staged, err := u.fetchVerified(ctx, rel, asset, v)
	if err != nil {
		if ctx.Err() != nil {
			return u.describe(rel)
		}
		log.Printf("update: %v", err)
		return u.set(func(s *Status) {
			s.State, s.Error, s.Downloaded, s.Total = StateError, err.Error(), 0, 0
		})
	}
	u.mu.Lock()
	old := u.st.Staged
	u.st.Staged = staged
	u.saveLocked()
	u.mu.Unlock()
	if old != nil && old.Path != staged.Path {
		u.removeStaged(old)
	}
	return u.describe(rel)
}

// fetchVerified downloads asset of rel into Dir/<version>/ and verifies it
// against the signed checksums.
func (u *Updater) fetchVerified(ctx context.Context, rel *Release, asset Asset, v Version) (*Staged, error) {
	sums, err := u.fetchSmall(ctx, rel, SumsName)
	if err != nil {
		return nil, err
	}
	sig, err := u.fetchSmall(ctx, rel, SigName)
	if err != nil {
		return nil, err
	}
	list, err := VerifySums(sums, sig, u.cfg.Key)
	if err != nil {
		return nil, err
	}
	want, ok := list[asset.Name]
	if !ok {
		return nil, ErrNoChecksum
	}
	name := filepath.Base(asset.Name)
	if name != asset.Name || name == "." || name == ".." {
		return nil, fmt.Errorf("unexpected file name %q", asset.Name)
	}
	dir := filepath.Join(u.cfg.Dir, v.String())
	dest := filepath.Join(dir, name)
	progress := func(n int64) { u.set(func(s *Status) { s.Downloaded = n }) }
	if err := fetch(ctx, u.cfg.HTTP, u.userAgent(), asset.DownloadURL, dest, asset.Size, MaxDownload, progress); err != nil {
		return nil, err
	}
	if err := VerifyFile(dest, want); err != nil {
		_ = os.Remove(dest)
		return nil, err
	}
	// Kept for Apply and the installer helper, which verify the file
	// again: the state file is not trusted with its checksum.
	if err := saveSums(dir, sums, sig); err != nil {
		return nil, err
	}
	return &Staged{Version: v.String(), Kind: u.cfg.Install.Kind, Path: dest, SHA256: hex.EncodeToString(want[:])}, nil
}

// fetchSmall downloads the release file name into memory.
func (u *Updater) fetchSmall(ctx context.Context, rel *Release, name string) ([]byte, error) {
	a, ok := rel.Asset(name)
	if !ok {
		return nil, fmt.Errorf("the release has no %s", name)
	}
	if a.Size > maxSumsSize {
		return nil, ErrTooLarge
	}
	tmp, err := os.MkdirTemp(u.cfg.Dir, ".sums-*")
	if err != nil {
		if err := os.MkdirAll(u.cfg.Dir, 0o700); err != nil {
			return nil, err
		}
		if tmp, err = os.MkdirTemp(u.cfg.Dir, ".sums-*"); err != nil {
			return nil, err
		}
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	path := filepath.Join(tmp, "file")
	if err := fetch(ctx, u.cfg.HTTP, u.userAgent(), a.DownloadURL, path, a.Size, maxSumsSize, nil); err != nil {
		return nil, err
	}
	f, err := os.Open(path) //nolint:gosec // our own temporary file
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, maxSumsSize))
}

// Skip skips version v ("" to skip none): it is no longer announced. A
// disabled updater skips nothing and saves nothing.
func (u *Updater) Skip(v string) Status {
	if u.Disabled() {
		return u.Status()
	}
	u.mu.Lock()
	u.st.Skipped = v
	u.saveLocked()
	u.status.Skipped = v != "" && u.status.Latest == v
	st, cb := u.status, u.onChange
	u.mu.Unlock()
	if cb != nil {
		cb(st)
	}
	return st
}

// ErrNotReady is returned by Apply when no update is staged.
var ErrNotReady = errors.New("no update is ready to install")

// Apply installs the staged update and starts the new Moraina with args
// (it waits for this process to exit, see WaitForExit): the caller then
// quits. The staged file is verified once more first.
func (u *Updater) Apply(args []string) error {
	if u.Disabled() {
		return errors.New(u.cfg.Disabled)
	}
	u.work.Lock()
	defer u.work.Unlock()
	u.mu.Lock()
	staged, ready := u.st.Staged, u.status.State == StateReady
	u.mu.Unlock()
	if staged == nil || !ready || staged.Kind != u.cfg.Install.Kind {
		return ErrNotReady
	}
	want, err := u.verifyStaged(staged)
	if err != nil {
		return err
	}
	args = append(args, fmt.Sprintf("%s=%d", WaitFlag, os.Getpid()))
	leftover, err := u.apply(staged, want, args)
	if err != nil {
		return err
	}
	u.mu.Lock()
	u.st.Cleanup = append(u.st.Cleanup, leftover...)
	u.saveLocked()
	u.mu.Unlock()
	return nil
}

// apply installs staged as its kind says and starts the new Moraina; it
// returns what is to be removed at the next start.
func (u *Updater) apply(staged *Staged, want [32]byte, args []string) ([]string, error) {
	in := u.cfg.Install
	switch in.Kind {
	case KindPortable, KindAppImage:
		return replaceFile(in.Path, staged.Path, want, func() error { return u.cfg.Start(in.Path, args) })
	case KindMacApp:
		return replaceBundle(in.Path, staged.Path, func(bundle string) error {
			return u.cfg.Start(openCmd, append([]string{"-n", bundle, "--args"}, args...))
		})
	case KindInstaller:
		helper, err := u.copyHelper()
		if err != nil {
			return nil, err
		}
		hargs := append([]string{
			HelperFlag,
			fmt.Sprintf("%s=%d", WaitFlag, os.Getpid()),
			"--installer=" + staged.Path,
			"--dir=" + in.Path,
			"--exe=" + filepath.Base(in.Exe),
			"--",
		}, withoutWait(args)...)
		return nil, u.cfg.Start(helper, hargs)
	case KindPackage:
		return nil, ErrNotReady
	default:
		return nil, ErrNotReady
	}
}

// withoutWait drops the --wait-pid argument: the helper passes its own.
func withoutWait(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if !strings.HasPrefix(a, WaitFlag+"=") {
			out = append(out, a)
		}
	}
	return out
}

// copyHelper copies the running exe to Dir/helper/, from where it runs the
// installer: the installer replaces the exe in the install folder, which
// therefore must not be running. (Its name avoids "update", "setup" and
// "install", which make Windows' installer detection ask for elevation.)
func (u *Updater) copyHelper() (string, error) {
	dir := filepath.Join(u.cfg.Dir, "helper")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dest := filepath.Join(dir, "moraina-helper"+filepath.Ext(u.cfg.Install.Exe))
	if err := copyFile(u.cfg.Install.Exe, dest, 0o700); err != nil {
		return "", err
	}
	return dest, nil
}

// cleanup removes what earlier updates left behind and a staged update
// that is no longer newer than this build.
func (u *Updater) cleanup() {
	u.mu.Lock()
	defer u.mu.Unlock()
	changed := false
	if len(u.st.Cleanup) > 0 {
		var left []string
		for _, p := range u.st.Cleanup {
			if !leftoverOf(u.cfg.Install.Path, p) {
				// Not something an update leaves: the state file is
				// in the user's profile and not trusted with paths.
				log.Printf("update: not removing %q", p)
				continue
			}
			if err := os.RemoveAll(p); err != nil {
				left = append(left, p)
			}
		}
		u.st.Cleanup, changed = left, true
	}
	sweepLeftovers(u.cfg.Install, u.cfg.Now())
	if st := u.st.Staged; st != nil {
		// Installed already, or not a complete, signed download (made
		// by an earlier version, or changed since): it goes, and a
		// newer release is downloaded again.
		_, _, ferr := stagedFile(u.cfg.Dir, st.Path, u.target())
		if ferr == nil {
			_, ferr = u.stagedSum(st)
		}
		if !u.newerLocked(st.Version) || st.Kind != u.cfg.Install.Kind || ferr != nil {
			u.removeStaged(st)
			u.st.Staged, changed = nil, true
		}
	}
	if _, err := os.Stat(filepath.Join(u.cfg.Dir, "helper")); err == nil {
		_ = os.RemoveAll(filepath.Join(u.cfg.Dir, "helper"))
	}
	if changed {
		u.saveLocked()
	}
}

// stagedSum returns the checksum of the staged file from the signed
// checksums beside it, checking that it is where the updater stages
// st.Version for this install.
func (u *Updater) stagedSum(st *Staged) ([32]byte, error) {
	dir, name, err := stagedFile(u.cfg.Dir, st.Path, u.target())
	if err != nil {
		return [32]byte{}, err
	}
	if v, _ := ParseVersion(st.Version); v.String() != filepath.Base(dir) {
		return [32]byte{}, ErrNotStaged
	}
	return stagedChecksum(dir, name, u.cfg.Key)
}

// verifyStaged verifies the staged file before it is installed: where the
// updater stages it, listed in the signed checksums kept beside it, with
// that checksum. It returns the checksum.
func (u *Updater) verifyStaged(st *Staged) ([32]byte, error) {
	want, err := u.stagedSum(st)
	if err != nil {
		return want, err
	}
	return want, VerifyFile(st.Path, want)
}

// removeStaged removes the folder of a staged update, if it is one the
// updater made (Dir/<version>).
func (u *Updater) removeStaged(st *Staged) {
	v, err := ParseVersion(st.Version)
	if err != nil || u.cfg.Dir == "" {
		return
	}
	dir := filepath.Join(u.cfg.Dir, v.String())
	if filepath.Dir(filepath.Clean(st.Path)) == dir {
		_ = os.RemoveAll(dir)
	}
}

// load reads the state file; a missing or broken one is a fresh start.
func (u *Updater) load() {
	data, err := os.ReadFile(filepath.Join(u.cfg.Dir, stateFile))
	if err != nil {
		return
	}
	var st persisted
	if json.Unmarshal(data, &st) == nil {
		u.mu.Lock()
		u.st = st
		u.mu.Unlock()
	}
}

// saveLocked writes the state file. Caller holds u.mu.
func (u *Updater) saveLocked() {
	if u.cfg.Dir == "" {
		return
	}
	data, err := json.MarshalIndent(u.st, "", "  ")
	if err != nil {
		return
	}
	if err := writeAtomic(filepath.Join(u.cfg.Dir, stateFile), data); err != nil {
		log.Printf("update: saving the state: %v", err)
	}
}
