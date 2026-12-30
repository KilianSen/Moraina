package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"moraina/internal/configdir"
	"moraina/internal/settings"
	"moraina/internal/update"
)

func TestParseArgsWaitPID(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		args []string
		pid  int
	}{
		{[]string{"--wait-pid=123"}, 123},
		{[]string{"--wait-pid", "456", "--scan", dir}, 456},
		{[]string{"--wait-pid=x"}, 0},
		{[]string{"--wait-pid=-4"}, 0},
		{nil, 0},
	} {
		l := parseArgs(tc.args)
		if l.waitPID != tc.pid {
			t.Errorf("parseArgs(%q).waitPID = %d, want %d", tc.args, l.waitPID, tc.pid)
		}
		// The PID is never taken for a folder to scan.
		if l.scanPath != "" && l.scanPath != dir {
			t.Errorf("parseArgs(%q) scans %q", tc.args, l.scanPath)
		}
	}
}

// setElevated makes Moraina see itself run as administrator or not for
// the rest of the test, whatever the test runs as (CI runners run
// elevated).
func setElevated(t *testing.T, elevated bool) {
	t.Helper()
	old := updatesElevated
	updatesElevated = func() bool { return elevated }
	t.Cleanup(func() { updatesElevated = old })
}

func TestUpdatesDisabled(t *testing.T) {
	skipInServerMode(t)
	if updatesDisabled("o/r", "dev", nil) == "" || updatesDisabled("o/r", "dev-1a2b3c4", nil) == "" {
		t.Error("a development build updates")
	}
	if updatesDisabled("", "2026.12.0", nil) == "" {
		t.Error("a build without a repository updates")
	}
	setElevated(t, true)
	if r := updatesDisabled("o/r", "2026.12.0", nil); !strings.Contains(r, "administrator") {
		t.Errorf("elevated: %q", r)
	}
	setElevated(t, false)
	if r := updatesDisabled("o/r", "2026.12.0", nil); r != "" {
		t.Errorf("a release build does not update: %s", r)
	}
	if r := updatesDisabled("o/r", "2026.12.0", os.ErrNotExist); !strings.Contains(r, "folder") {
		t.Errorf("without a config folder: %q", r)
	}
}

// An instance running as administrator skips no version: it would write
// its user's update state.
func TestSkipVersionElevated(t *testing.T) {
	dir := t.TempDir()
	s := &UpdateService{u: update.New(update.Config{Repo: "o/r", Current: "2026.12.0", Dir: dir})}
	setElevated(t, true)
	if st := s.SkipVersion("2026.12.3"); st.Skipped {
		t.Errorf("elevated skip: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "state.json")); err == nil {
		t.Error("an elevated instance saved the update state")
	}
}

func TestUpdateTabArgs(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	rootA, rootB := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(rootA, "a.bin"), 100)
	writeFile(t, filepath.Join(rootB, "b.bin"), 100)
	s := &DiskService{}
	a := s.testScan(t, rootA)
	b := s.testScan(t, rootB)
	saved := filepath.Join(t.TempDir(), "b"+snapshotExt)
	if err := s.saveScanTo(b.Generation, saved); err != nil {
		t.Fatal(err)
	}
	opened, err := s.OpenScan(saved, b.Generation)
	if err != nil {
		t.Fatal(err)
	}
	// Restarting to update reopens the saved scan rather than rescanning it.
	got, found := s.tabArgs(opened.Generation, false)
	want := []string{"--scan", rootA, "--open", saved, "--active", "1"}
	if !found || !slices.Equal(got, want) {
		t.Errorf("tabArgs = %q, %v; want %q", got, found, want)
	}
	// No tab shown (the welcome screen): no --active.
	got, found = s.tabArgs(0, false)
	if found || !slices.Equal(got, []string{"--scan", rootA, "--open", saved}) {
		t.Errorf("without an active tab: %q", got)
	}
	_ = a
	if r := s.busyReason(); r != "" {
		t.Errorf("idle service busy: %s", r)
	}
	s.trashing.Add(1)
	if r := s.busyReason(); !strings.Contains(r, "moved") {
		t.Errorf("busy while trashing: %q", r)
	}
	s.trashing.Add(-1)
}

// TestUpdateServiceEndToEnd runs a release build's updater against a fake
// release server on loopback, found through MORAINA_UPDATE_URL: it checks,
// downloads, verifies and stages a portable exe (a temporary copy), then
// installs it as "Restart to update" does.
func TestUpdateServiceEndToEnd(t *testing.T) {
	skipInServerMode(t)
	cfgDir := t.TempDir()
	t.Setenv(configdir.EnvOverride, cfgDir)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const name = "moraina-2026.12.3-windows-amd64-portable.exe"
	exeData := []byte("new portable exe")
	sum := sha256.Sum256(exeData)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	files := map[string][]byte{name: exeData, update.SumsName: sums, update.SigName: update.Sign(sums, priv)}
	var mu sync.Mutex
	var agents []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		agents = append(agents, r.Header.Get("User-Agent"))
		mu.Unlock()
		if n, ok := strings.CutPrefix(r.URL.Path, "/dl/"); ok && files[n] != nil {
			w.Header().Set("Content-Length", strconv.Itoa(len(files[n])))
			_, _ = w.Write(files[n])
			return
		}
		if r.URL.Path != "/repos/o/r/releases/latest" {
			http.NotFound(w, r)
			return
		}
		rel := update.Release{TagName: "v2026.12.3", HTMLURL: "http://" + r.Host + "/o/r/releases/tag/v2026.12.3"}
		for n, d := range files {
			rel.Assets = append(rel.Assets, update.Asset{Name: n, Size: int64(len(d)), DownloadURL: "http://" + r.Host + "/dl/" + n})
		}
		_ = json.NewEncoder(w).Encode(rel)
	}))
	defer srv.Close()
	t.Setenv(update.EnvURL, srv.URL)

	setElevated(t, false)
	cfg := updateConfig("o/r", "2026.11.0")
	if cfg.Disabled != "" || cfg.API != srv.URL || cfg.Dir != filepath.Join(cfgDir, "updates") {
		t.Fatalf("config: %+v", cfg)
	}
	// The test binary stands in for nothing: install into a copy.
	exe := filepath.Join(t.TempDir(), "moraina.exe")
	if err := os.WriteFile(exe, []byte("old portable exe"), 0o700); err != nil {
		t.Fatal(err)
	}
	var startedWith []string
	cfg.Key, cfg.OS, cfg.Arch = pub, "windows", "amd64"
	cfg.Install = update.Install{Kind: update.KindPortable, Path: exe, Exe: exe}
	cfg.Start = func(path string, args []string) error {
		startedWith = append([]string{path}, args...)
		return nil
	}
	prefs, _ := settings.Open("")
	disk := &DiskService{prefs: prefs}
	s := newUpdateService(prefs, disk, nil, cfg)

	st := s.CheckNow()
	if st.State != update.StateReady || st.Latest != "2026.12.3" || st.Current != "2026.11.0" {
		t.Fatalf("CheckNow: %+v", st)
	}
	for _, a := range agents {
		if a != "Moraina/2026.11.0" {
			t.Errorf("User-Agent %q", a)
		}
	}
	if !releasePageOK(st.ReleaseURL) || releasePageOK("https://evil.example/x") {
		t.Error("release page check")
	}

	if err := s.RestartToUpdate(0); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "new portable exe" {
		t.Errorf("exe now %q", b)
	}
	want := []string{exe, fmt.Sprintf("--wait-pid=%d", os.Getpid())}
	if !slices.Equal(startedWith, want) {
		t.Errorf("started %q, want %q", startedWith, want)
	}
}
