package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeRelease serves a GitHub-like latest release with its files.
type fakeRelease struct {
	srv *httptest.Server

	mu       sync.Mutex
	tag      string
	files    map[string][]byte // name -> served contents
	limited  bool
	api, dls map[string]int
}

const newExe = "the new DiskVis exe"

// newFakeRelease serves release v2026.12.3 with a portable exe and an
// installer, SHA256SUMS of them and its signature by priv (none if nil).
func newFakeRelease(t *testing.T, priv ed25519.PrivateKey) *fakeRelease {
	t.Helper()
	f := &fakeRelease{tag: "v2026.12.3", api: map[string]int{}, dls: map[string]int{}}
	f.files = map[string][]byte{
		"diskvis-2026.12.3-windows-amd64-portable.exe": []byte(newExe),
		"diskvis-2026.12.3-windows-amd64-setup.exe":    []byte("the new installer"),
		"diskvis-2026.12.3-linux-x86_64.AppImage":      []byte("the new AppImage"),
	}
	var sums strings.Builder
	for _, n := range slices.Sorted(func(yield func(string) bool) {
		for n := range f.files {
			if !yield(n) {
				return
			}
		}
	}) {
		sums.WriteString(sumLine(f.files[n], n))
	}
	f.files[SumsName] = []byte(sums.String())
	if priv != nil {
		f.files[SigName] = Sign(f.files[SumsName], priv)
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRelease) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if name, ok := strings.CutPrefix(r.URL.Path, "/dl/"); ok {
		f.dls[name]++
		data, ok := f.files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data)
		return
	}
	if r.URL.Path != "/repos/o/r/releases/latest" {
		http.NotFound(w, r)
		return
	}
	f.api[r.Header.Get("If-None-Match")]++
	if f.limited {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
		return
	}
	etag := fmt.Sprintf(`"%s-%d"`, f.tag, len(f.files))
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	rel := Release{
		TagName: f.tag, HTMLURL: "https://github.com/o/r/releases/tag/" + f.tag,
		PublishedAt: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
	}
	for name, data := range f.files {
		rel.Assets = append(rel.Assets, Asset{Name: name, Size: int64(len(data)), DownloadURL: f.srv.URL + "/dl/" + name})
	}
	w.Header().Set("ETag", etag)
	_ = json.NewEncoder(w).Encode(rel)
}

func (f *fakeRelease) downloads(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dls[name]
}

func (f *fakeRelease) apiCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.api {
		n += c
	}
	return n
}

// started records the programs an updater started.
type started struct {
	mu    sync.Mutex
	calls [][]string
	err   error
}

func (s *started) start(path string, args []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, append([]string{path}, args...))
	return s.err
}

// portableSetup is a portable "exe" in a temporary folder and an updater
// for it, as version current.
func portableSetup(t *testing.T, f *fakeRelease, key ed25519.PublicKey, current string) (*Updater, string, *started) {
	t.Helper()
	root := t.TempDir()
	exe := filepath.Join(root, "app", "diskvis.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("the old exe"), 0o700); err != nil {
		t.Fatal(err)
	}
	st := &started{}
	u := New(Config{
		Repo: "o/r", Current: current, Dir: filepath.Join(root, "config", "updates"),
		API: f.srv.URL, OS: "windows", Arch: "amd64",
		Install: Install{Kind: KindPortable, Path: exe, Exe: exe},
		Key:     key, HTTP: f.srv.Client(), Start: st.start,
	})
	return u, exe, st
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPortableEndToEnd(t *testing.T) {
	pub, priv := newKey(t)
	f := newFakeRelease(t, priv)
	u, exe, st := portableSetup(t, f, pub, "2026.11.2")
	var events []State
	u.OnChange(func(s Status) { events = append(events, s.State) })
	ctx := context.Background()

	s := u.Check(ctx, false, true)
	if s.State != StateReady || s.Latest != "2026.12.3" || !s.CanInstall || s.LastCheck == 0 ||
		s.ReleaseURL != "https://github.com/o/r/releases/tag/v2026.12.3" {
		t.Fatalf("after the check: %+v", s)
	}
	if !slices.Contains(events, StateChecking) || !slices.Contains(events, StateDownloading) {
		t.Errorf("events %v", events)
	}
	staged := filepath.Join(u.cfg.Dir, "2026.12.3", "diskvis-2026.12.3-windows-amd64-portable.exe")
	if readFile(t, staged) != newExe {
		t.Fatal("the staged file is not the release's")
	}
	if f.downloads("diskvis-2026.12.3-windows-amd64-setup.exe") != 0 {
		t.Error("downloaded the installer too")
	}

	// A second check is answered "not modified" and downloads nothing.
	if s := u.Check(ctx, true, true); s.State != StateReady {
		t.Fatalf("second check: %+v", s)
	}
	f.mu.Lock()
	withETag := f.api[`"v2026.12.3-5"`]
	f.mu.Unlock()
	if f.downloads("diskvis-2026.12.3-windows-amd64-portable.exe") != 1 || withETag != 1 {
		t.Errorf("second check downloaded again (%d) or sent no ETag (%d)",
			f.downloads("diskvis-2026.12.3-windows-amd64-portable.exe"), withETag)
	}

	// The state survives a restart.
	u2 := New(u.cfg)
	if s := u2.Status(); s.State != StateReady || s.Latest != "2026.12.3" {
		t.Fatalf("after a restart: %+v", s)
	}

	if err := u2.Apply([]string{"--scan", "/x"}); err != nil {
		t.Fatal(err)
	}
	if readFile(t, exe) != newExe || readFile(t, exe+".old") != "the old exe" {
		t.Error("the exe was not replaced")
	}
	if _, err := os.Stat(exe + ".new"); !errors.Is(err, os.ErrNotExist) {
		t.Error(".new left behind")
	}
	want := []string{exe, "--scan", "/x", fmt.Sprintf("%s=%d", WaitFlag, os.Getpid())}
	if len(st.calls) != 1 || !slices.Equal(st.calls[0], want) {
		t.Errorf("started %v, want %v", st.calls, want)
	}

	// The new version cleans up after the update.
	cfg := u.cfg
	cfg.Current = "2026.12.3"
	u3 := New(cfg)
	if _, err := os.Stat(exe + ".old"); !errors.Is(err, os.ErrNotExist) {
		t.Error("the old exe was not removed")
	}
	if _, err := os.Stat(filepath.Dir(staged)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the download was not removed")
	}
	if s := u3.Check(ctx, true, true); s.State != StateUpToDate {
		t.Errorf("new version: %+v", s)
	}
}

func TestNotifyOnly(t *testing.T) {
	pub, priv := newKey(t)
	f := newFakeRelease(t, priv)

	// No key built in (the placeholder).
	u, _, _ := portableSetup(t, f, nil, "2026.11.2")
	s := u.Check(context.Background(), false, true)
	if s.State != StateAvailable || s.CanInstall || !strings.Contains(s.Note, "verify") {
		t.Errorf("without a key: %+v", s)
	}
	if err := u.Apply(nil); !errors.Is(err, ErrNotReady) {
		t.Errorf("Apply without a key: %v", err)
	}

	// A package manager's install.
	u, _, _ = portableSetup(t, f, pub, "2026.11.2")
	u.cfg.OS, u.cfg.Install.Kind = "linux", KindPackage
	if s := u.Check(context.Background(), false, true); s.State != StateAvailable || s.CanInstall ||
		!strings.Contains(s.Note, "package manager") {
		t.Errorf("package: %+v", s)
	}

	// Not writable.
	u, _, _ = portableSetup(t, f, pub, "2026.11.2")
	u.cfg.Install.Unwritable = os.ErrPermission
	if s := u.Check(context.Background(), false, true); s.State != StateAvailable || s.CanInstall {
		t.Errorf("unwritable: %+v", s)
	}

	// Unsigned release.
	delete(f.files, SigName)
	u, _, _ = portableSetup(t, f, pub, "2026.11.2")
	if s := u.Check(context.Background(), false, true); s.State != StateAvailable || s.CanInstall ||
		!strings.Contains(s.Note, "not signed") {
		t.Errorf("unsigned: %+v", s)
	}
	for name := range f.files {
		if f.downloads(name) != 0 {
			t.Errorf("downloaded %s while only notifying", name)
		}
	}
}

func TestRefusesBadDownloads(t *testing.T) {
	pub, priv := newKey(t)

	// A file that does not match its checksum.
	f := newFakeRelease(t, priv)
	f.files["diskvis-2026.12.3-windows-amd64-portable.exe"] = []byte("evil exe, same len")
	u, exe, _ := portableSetup(t, f, pub, "2026.11.2")
	s := u.Check(context.Background(), false, true)
	if s.State != StateError || !strings.Contains(s.Error, ErrBadChecksum.Error()) {
		t.Errorf("tampered file: %+v", s)
	}
	if err := u.Apply(nil); !errors.Is(err, ErrNotReady) || readFile(t, exe) != "the old exe" {
		t.Errorf("Apply after a bad download: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(u.cfg.Dir, "2026.12.3"))
	if len(entries) != 0 {
		t.Errorf("the bad file was kept: %v", entries)
	}

	// Checksums signed with another key.
	_, otherPriv := newKey(t)
	f = newFakeRelease(t, otherPriv)
	u, _, _ = portableSetup(t, f, pub, "2026.11.2")
	if s := u.Check(context.Background(), false, true); s.State != StateError ||
		!strings.Contains(s.Error, ErrBadSignature.Error()) {
		t.Errorf("other key: %+v", s)
	}
	if f.downloads("diskvis-2026.12.3-windows-amd64-portable.exe") != 0 {
		t.Error("downloaded the file before checking the signature")
	}
}

func TestNotifyModeDownloadAndSkip(t *testing.T) {
	pub, priv := newKey(t)
	f := newFakeRelease(t, priv)
	u, _, _ := portableSetup(t, f, pub, "2026.11.2")
	ctx := context.Background()
	if s := u.Check(ctx, false, false); s.State != StateAvailable || !s.CanInstall {
		t.Fatalf("notify mode: %+v", s)
	}
	if s := u.Skip("2026.12.3"); !s.Skipped {
		t.Error("not skipped")
	}
	if s := u.Check(ctx, false, true); s.State != StateAvailable || !s.Skipped {
		t.Errorf("a skipped version was downloaded: %+v", s)
	}
	if s := u.Skip(""); s.Skipped {
		t.Error("still skipped")
	}
	if s := u.Download(ctx); s.State != StateReady {
		t.Errorf("Download: %+v", s)
	}
}

func TestRateLimit(t *testing.T) {
	pub, priv := newKey(t)
	f := newFakeRelease(t, priv)
	f.limited = true
	u, _, _ := portableSetup(t, f, pub, "2026.11.2")
	ctx := context.Background()
	if s := u.Check(ctx, false, true); s.State != StateError || !strings.Contains(s.Error, "limit") {
		t.Fatalf("rate limited: %+v", s)
	}
	if _, retry := u.LastCheck(); retry.IsZero() {
		t.Error("no retry time kept")
	}
	u.Check(ctx, false, true)
	if f.apiCalls() != 1 {
		t.Errorf("a scheduled check asked again during the limit: %d calls", f.apiCalls())
	}
	f.mu.Lock()
	f.limited = false
	f.mu.Unlock()
	if s := u.Check(ctx, true, true); s.State != StateReady {
		t.Errorf("manual check after the limit: %+v", s)
	}
	if _, retry := u.LastCheck(); !retry.IsZero() {
		t.Error("the retry time was kept after a successful check")
	}
}

func TestUpToDateAndDisabled(t *testing.T) {
	pub, priv := newKey(t)
	f := newFakeRelease(t, priv)
	u, _, _ := portableSetup(t, f, pub, "2026.12.3")
	if s := u.Check(context.Background(), true, true); s.State != StateUpToDate || s.Latest != "2026.12.3" {
		t.Errorf("same version: %+v", s)
	}
	u, _, _ = portableSetup(t, f, pub, "2027.1.0")
	if s := u.Check(context.Background(), true, true); s.State != StateUpToDate {
		t.Errorf("newer build: %+v", s)
	}

	d := New(Config{Disabled: "development build", Current: "dev"})
	if s := d.Check(context.Background(), true, true); s.State != StateDisabled || s.Note != "development build" {
		t.Errorf("disabled: %+v", s)
	}
	if f.apiCalls() != 2 {
		t.Errorf("a disabled updater asked GitHub: %d", f.apiCalls())
	}
}

func TestReplaceFileRollback(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "diskvis")
	staged := filepath.Join(dir, "staged")
	_ = os.WriteFile(target, []byte("old"), 0o700)
	_ = os.WriteFile(staged, []byte("new"), 0o600)
	want := sha256.Sum256([]byte("new"))

	if _, err := replaceFile(target, staged, want, func() error { return errors.New("no start") }); err == nil {
		t.Fatal("no error")
	}
	if readFile(t, target) != "old" {
		t.Error("the old file did not come back")
	}
	for _, p := range []string{target + ".new", target + ".old"} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s left behind", p)
		}
	}

	if _, err := replaceFile(target, staged, sha256.Sum256([]byte("other")), func() error { return nil }); !errors.Is(err, ErrBadChecksum) {
		t.Errorf("wrong checksum: %v", err)
	}
	if readFile(t, target) != "old" {
		t.Error("replaced despite the wrong checksum")
	}

	left, err := replaceFile(target, staged, want, func() error { return nil })
	if err != nil || readFile(t, target) != "new" || len(left) != 1 || left[0] != target+".old" {
		t.Errorf("replace: %v %v", left, err)
	}
	if fi, _ := os.Stat(target); runtime.GOOS != "windows" && fi.Mode().Perm()&0o100 == 0 {
		t.Error("the new file is not executable")
	}
}

func TestInstallerApply(t *testing.T) {
	pub, priv := newKey(t)
	f := newFakeRelease(t, priv)
	u, exe, st := portableSetup(t, f, pub, "2026.11.2")
	installDir := filepath.Dir(exe)
	u.cfg.Install = Install{Kind: KindInstaller, Path: installDir, Exe: exe}
	if s := u.Check(context.Background(), false, true); s.State != StateReady {
		t.Fatalf("check: %+v", s)
	}
	if err := u.Apply([]string{"--open", "/a.diskvis"}); err != nil {
		t.Fatal(err)
	}
	if len(st.calls) != 1 {
		t.Fatalf("started %v", st.calls)
	}
	call := st.calls[0]
	helper := filepath.Join(u.cfg.Dir, "helper", "diskvis-helper.exe")
	if call[0] != helper || readFile(t, helper) != "the old exe" {
		t.Errorf("helper %s", call[0])
	}
	sum := sha256.Sum256([]byte("the new installer"))
	wantArgs := []string{
		HelperFlag, fmt.Sprintf("%s=%d", WaitFlag, os.Getpid()),
		"--installer=" + filepath.Join(u.cfg.Dir, "2026.12.3", "diskvis-2026.12.3-windows-amd64-setup.exe"),
		"--sha256=" + hex.EncodeToString(sum[:]), "--dir=" + installDir, "--exe=diskvis.exe",
		"--", "--open", "/a.diskvis",
	}
	if !slices.Equal(call[1:], wantArgs) {
		t.Errorf("helper args\n %v\nwant\n %v", call[1:], wantArgs)
	}
	if readFile(t, exe) != "the old exe" {
		t.Error("the installed exe was touched")
	}
	// The next start removes the helper.
	New(u.cfg)
	if _, err := os.Stat(helper); !errors.Is(err, os.ErrNotExist) {
		t.Error("helper left behind")
	}
}

func TestHelperVerifiesInstaller(t *testing.T) {
	dir := t.TempDir()
	inst := filepath.Join(dir, "setup.exe")
	_ = os.WriteFile(inst, []byte("tampered"), 0o600)
	sum := sha256.Sum256([]byte("original"))
	if err := installVerified(inst, hex.EncodeToString(sum[:]), dir); !errors.Is(err, ErrBadChecksum) {
		t.Errorf("tampered installer: %v", err)
	}
	if err := installVerified(inst, "zz", dir); err == nil {
		t.Error("bad checksum argument accepted")
	}
	if code := RunHelper([]string{"--dir=relative", "--installer=" + inst}); code != 2 {
		t.Errorf("relative dir: exit %d", code)
	}
}

// A private repository (or one without releases) answers 404 to a check
// without signing in: updates are unavailable, quietly, and later checks
// go on as scheduled.
func TestPrivateRepository(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	pub, _ := newKey(t)
	u := New(Config{
		Repo: "o/private", Current: "2026.11.0", Dir: t.TempDir(), API: srv.URL, OS: "windows",
		Arch: "amd64", Install: Install{Kind: KindPortable}, Key: pub, HTTP: srv.Client(),
	})
	for range 2 {
		s := u.Check(context.Background(), false, true)
		if s.State != StateUnavailable || s.Error != "" || s.LastCheck == 0 || !strings.Contains(s.Note, "private") {
			t.Fatalf("private repository: %+v", s)
		}
	}
	if last, retry := u.LastCheck(); last.IsZero() || !retry.IsZero() {
		t.Errorf("last check %v, retry %v", last, retry)
	}
	if calls.Load() != 2 {
		t.Errorf("%d requests", calls.Load())
	}
}
