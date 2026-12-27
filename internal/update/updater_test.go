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
	"net/url"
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

const newExe = "the new Moraina exe"

// newFakeRelease serves release v2026.12.3 with a portable exe and an
// installer, SHA256SUMS of them and its signature by priv (none if nil).
func newFakeRelease(t *testing.T, priv ed25519.PrivateKey) *fakeRelease {
	t.Helper()
	f := &fakeRelease{tag: "v2026.12.3", api: map[string]int{}, dls: map[string]int{}}
	f.files = map[string][]byte{
		"moraina-2026.12.3-windows-amd64-portable.exe": []byte(newExe),
		"moraina-2026.12.3-windows-amd64-setup.exe":    []byte("the new installer"),
		"moraina-2026.12.3-linux-x86_64.AppImage":      []byte("the new AppImage"),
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
	exe := filepath.Join(root, "app", "moraina.exe")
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
	staged := filepath.Join(u.cfg.Dir, "2026.12.3", "moraina-2026.12.3-windows-amd64-portable.exe")
	if readFile(t, staged) != newExe {
		t.Fatal("the staged file is not the release's")
	}
	if f.downloads("moraina-2026.12.3-windows-amd64-setup.exe") != 0 {
		t.Error("downloaded the installer too")
	}

	// A second check is answered "not modified" and downloads nothing.
	if s := u.Check(ctx, true, true); s.State != StateReady {
		t.Fatalf("second check: %+v", s)
	}
	f.mu.Lock()
	withETag := f.api[`"v2026.12.3-5"`]
	f.mu.Unlock()
	if f.downloads("moraina-2026.12.3-windows-amd64-portable.exe") != 1 || withETag != 1 {
		t.Errorf("second check downloaded again (%d) or sent no ETag (%d)",
			f.downloads("moraina-2026.12.3-windows-amd64-portable.exe"), withETag)
	}

	// The state survives a restart.
	u2 := New(u.cfg)
	if s := u2.Status(); s.State != StateReady || s.Latest != "2026.12.3" {
		t.Fatalf("after a restart: %+v", s)
	}

	if err := u2.Apply([]string{"--scan", "/x"}); err != nil {
		t.Fatal(err)
	}
	olds := siblings(t, exe, ".moraina.exe.old-*")
	if readFile(t, exe) != newExe || len(olds) != 1 || readFile(t, olds[0]) != "the old exe" {
		t.Error("the exe was not replaced")
	}
	if news := siblings(t, exe, ".moraina.exe.new-*"); len(news) != 0 {
		t.Errorf(".new left behind: %v", news)
	}
	want := []string{exe, "--scan", "/x", fmt.Sprintf("%s=%d", WaitFlag, os.Getpid())}
	if len(st.calls) != 1 || !slices.Equal(st.calls[0], want) {
		t.Errorf("started %v, want %v", st.calls, want)
	}

	// The new version cleans up after the update.
	cfg := u.cfg
	cfg.Current = "2026.12.3"
	u3 := New(cfg)
	if _, err := os.Stat(olds[0]); !errors.Is(err, os.ErrNotExist) {
		t.Error("the old exe was not removed")
	}
	if _, err := os.Stat(filepath.Dir(staged)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the download was not removed")
	}
	if s := u3.Check(ctx, true, true); s.State != StateUpToDate {
		t.Errorf("new version: %+v", s)
	}
}

// siblings returns the files beside path matching pattern.
func siblings(t *testing.T, path, pattern string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(filepath.Dir(path), pattern))
	if err != nil {
		t.Fatal(err)
	}
	return m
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
	f.files["moraina-2026.12.3-windows-amd64-portable.exe"] = []byte("evil exe, same len")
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
	if f.downloads("moraina-2026.12.3-windows-amd64-portable.exe") != 0 {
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

// A disabled updater skips nothing and writes no state.
func TestSkipDisabled(t *testing.T) {
	dir := t.TempDir()
	d := New(Config{Disabled: "server build", Current: "2026.12.0", Dir: dir})
	before := d.Status()
	if s := d.Skip("2026.12.3"); s != before {
		t.Errorf("skip changed the status: %+v, was %+v", s, before)
	}
	if _, err := os.Stat(filepath.Join(dir, stateFile)); err == nil {
		t.Error("a disabled updater saved its state")
	}
}

func TestReplaceFileRollback(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "moraina")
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
	if left := siblings(t, target, ".moraina.*"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}

	if _, err := replaceFile(target, staged, sha256.Sum256([]byte("other")), func() error { return nil }); !errors.Is(err, ErrBadChecksum) {
		t.Errorf("wrong checksum: %v", err)
	}
	if readFile(t, target) != "old" {
		t.Error("replaced despite the wrong checksum")
	}

	// A link planted where the new file used to go (a fixed name) is
	// not written through.
	victim := filepath.Join(dir, "victim")
	_ = os.WriteFile(victim, []byte("victim"), 0o600)
	_ = os.Symlink(victim, target+".new") // may fail on Windows without the privilege
	left, err := replaceFile(target, staged, want, func() error { return nil })
	if err != nil || readFile(t, target) != "new" || len(left) != 1 || !leftoverOf(target, left[0]) ||
		readFile(t, left[0]) != "old" {
		t.Errorf("replace: %v %v", left, err)
	}
	if readFile(t, victim) != "victim" {
		t.Error("wrote through a planted link")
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
	if err := u.Apply([]string{"--open", "/a.moraina"}); err != nil {
		t.Fatal(err)
	}
	if len(st.calls) != 1 {
		t.Fatalf("started %v", st.calls)
	}
	call := st.calls[0]
	helper := filepath.Join(u.cfg.Dir, "helper", "moraina-helper.exe")
	if call[0] != helper || readFile(t, helper) != "the old exe" {
		t.Errorf("helper %s", call[0])
	}
	wantArgs := []string{
		HelperFlag, fmt.Sprintf("%s=%d", WaitFlag, os.Getpid()),
		"--installer=" + filepath.Join(u.cfg.Dir, "2026.12.3", "moraina-2026.12.3-windows-amd64-setup.exe"),
		"--dir=" + installDir, "--exe=moraina.exe",
		"--", "--open", "/a.moraina",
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
	pub, priv := newKey(t)
	updates := t.TempDir()
	name := "moraina-2026.12.3-windows-amd64-setup.exe"
	vdir := filepath.Join(updates, "2026.12.3")
	inst := filepath.Join(vdir, name)
	stage := func(contents string, key ed25519.PrivateKey) {
		t.Helper()
		if err := os.MkdirAll(vdir, 0o700); err != nil {
			t.Fatal(err)
		}
		sums := []byte(sumLine([]byte("original"), name))
		if err := os.WriteFile(inst, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := saveSums(vdir, sums, Sign(sums, key)); err != nil {
			t.Fatal(err)
		}
	}
	cfg := helperConfig{
		key: pub, updates: updates, target: Target{OS: "windows", Arch: "amd64", Kind: KindInstaller},
		installDir: func(string) bool { return true },
	}
	check := func(path string) error {
		f, err := checkInstaller(path, cfg)
		if err == nil {
			_ = f.Close()
		}
		return err
	}

	stage("original", priv)
	if err := check(inst); err != nil {
		t.Fatalf("genuine installer: %v", err)
	}
	stage("tampered", priv)
	if err := check(inst); !errors.Is(err, ErrBadChecksum) {
		t.Errorf("tampered installer: %v", err)
	}
	// Checksums made up by someone else (the state file, or the files
	// beside the installer, are anyone's to change).
	_, otherPriv := newKey(t)
	stage("original", otherPriv)
	if err := check(inst); !errors.Is(err, ErrBadSignature) {
		t.Errorf("checksums signed with another key: %v", err)
	}
	stage("original", priv)
	// Anywhere but a staged update in the updater's folder.
	elsewhere := filepath.Join(t.TempDir(), "2026.12.3", name)
	_ = os.MkdirAll(filepath.Dir(elsewhere), 0o700)
	for _, p := range []string{
		elsewhere,
		filepath.Join(vdir, "other.exe"),
		filepath.Join(updates, "v2026.12.3", name),
		filepath.Join(updates, name),
		"relative.exe",
	} {
		if err := check(p); !errors.Is(err, ErrNotStaged) {
			t.Errorf("%s: %v", p, err)
		}
	}
	if code := runHelper([]string{"--dir=relative", "--installer=" + inst}, cfg); code != 2 {
		t.Errorf("relative dir: exit %d", code)
	}
	cfg.installDir = func(string) bool { return false }
	if code := runHelper([]string{"--dir=" + updates, "--installer=" + inst}, cfg); code != 2 {
		t.Errorf("not an install folder: exit %d", code)
	}
}

// The state file is in the user's profile, where any program the user
// runs can change it: it must not get anything installed that the
// release's signed checksums do not list, nor anything removed outside the
// updater's files.
func TestStateFileNotTrusted(t *testing.T) {
	pub, priv := newKey(t)
	f := newFakeRelease(t, priv)
	u, exe, st := portableSetup(t, f, pub, "2026.11.2")
	if s := u.Check(context.Background(), false, true); s.State != StateReady {
		t.Fatalf("check: %+v", s)
	}
	staged := *u.st.Staged
	evil := []byte("evil exe")
	evilSum := sha256.Sum256(evil)
	edit := func(fn func(*persisted)) *Updater {
		t.Helper()
		var p persisted
		path := filepath.Join(u.cfg.Dir, stateFile)
		if err := json.Unmarshal([]byte(readFile(t, path)), &p); err != nil {
			t.Fatal(err)
		}
		fn(&p)
		b, _ := json.Marshal(p)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return New(u.cfg)
	}

	// The staged file replaced, the state file given its checksum.
	if err := os.WriteFile(staged.Path, evil, 0o600); err != nil {
		t.Fatal(err)
	}
	u2 := edit(func(p *persisted) { p.Staged.SHA256 = hex.EncodeToString(evilSum[:]) })
	if err := u2.Apply(nil); !errors.Is(err, ErrBadChecksum) {
		t.Errorf("replaced staged file: %v", err)
	}

	// A file elsewhere, with its checksum.
	other := filepath.Join(t.TempDir(), "2026.12.3", filepath.Base(staged.Path))
	_ = os.MkdirAll(filepath.Dir(other), 0o700)
	_ = os.WriteFile(other, evil, 0o600)
	u3 := edit(func(p *persisted) { p.Staged.Path = other })
	if err := u3.Apply(nil); !errors.Is(err, ErrNotReady) {
		t.Errorf("staged file elsewhere: %v", err)
	}
	if readFile(t, exe) != "the old exe" || len(st.calls) != 0 {
		t.Error("installed a file the signed checksums do not list")
	}
	if readFile(t, other) != "evil exe" {
		t.Error("removed a file outside the updater's folder")
	}

	// Removal only of what updates leave behind.
	victimDir := t.TempDir()
	victim := filepath.Join(victimDir, "precious")
	_ = os.WriteFile(victim, []byte("x"), 0o600)
	legacy := exe + ".old"
	fresh := filepath.Join(filepath.Dir(exe), ".moraina.exe.old-abc")
	for _, p := range []string{legacy, fresh} {
		_ = os.WriteFile(p, []byte("old"), 0o600)
	}
	edit(func(p *persisted) {
		p.Cleanup = []string{victimDir, victim, filepath.Dir(exe), exe, legacy, fresh}
		// An old version, so that its folder would be removed.
		p.Staged = &Staged{Version: "2026.1.0", Kind: KindPortable, Path: filepath.Join(victimDir, "x")}
	})
	if readFile(t, victim) != "x" || readFile(t, exe) != "the old exe" {
		t.Error("removed something outside the updater's files")
	}
	for _, p := range []string{legacy, fresh} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was not removed", p)
		}
	}
}

func TestLeftoverOf(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "moraina.exe")
	app := filepath.Join(dir, "Moraina.app")
	cases := []struct {
		target, p string
		want      bool
	}{
		{exe, filepath.Join(dir, ".moraina.exe.old-1x"), true},
		{exe, exe + ".old", true},
		{app, app + ".old-123", true},
		{app, filepath.Join(dir, ".moraina-update-42"), true},
		{exe, exe, false},
		{exe, dir, false},
		{exe, filepath.Join(dir, "other.old"), false},
		{exe, filepath.Join(dir, "sub", ".moraina.exe.old-1"), false},
		{exe, filepath.Join(dir, ".moraina.exe.old-1", ".."), false},
		{exe, ".moraina.exe.old-1", false},
		{"", filepath.Join(dir, ".moraina-update-1"), false},
	}
	for _, c := range cases {
		if got := leftoverOf(c.target, c.p); got != c.want {
			t.Errorf("leftoverOf(%q, %q) = %v", c.target, c.p, got)
		}
	}
}

func TestDownloadOnlyFromGitHub(t *testing.T) {
	for s, want := range map[string]bool{
		"https://github.com/o/r/releases/download/v1/x":         true,
		"https://api.github.com/repos/o/r/releases/assets/1":    true,
		"https://release-assets.githubusercontent.com/github/x": true,
		"https://objects.githubusercontent.com/x":               true,
		"http://github.com/o/r/releases/download/v1/x":          false,
		"https://github.com.evil.example/x":                     false,
		"https://evilgithubusercontent.com/x":                   false,
		"https://example.com/x":                                 false,
		"http://127.0.0.1:8080/x":                               true,
		"http://localhost/x":                                    true,
		"file:///C:/x":                                          false,
	} {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		if got := allowedURL(u); got != want {
			t.Errorf("allowedURL(%s) = %v", s, got)
		}
	}

	// A redirect elsewhere is not followed.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.invalid/evil", http.StatusFound)
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "f")
	err := fetch(context.Background(), srv.Client(), "test", srv.URL+"/x", dest, 0, 100, nil)
	if !errors.Is(err, errUntrustedHost) {
		t.Errorf("redirect elsewhere: %v", err)
	}
	if err := fetch(context.Background(), srv.Client(), "test", "http://example.invalid/x", dest, 0, 100, nil); !errors.Is(err, errUntrustedHost) {
		t.Errorf("plain HTTP: %v", err)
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
