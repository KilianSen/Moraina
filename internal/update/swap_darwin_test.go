package update

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// makeBundle creates <dir>/<name>.app with an executable that holds "old".
func makeBundle(t *testing.T, dir, name string) string {
	t.Helper()
	app := filepath.Join(dir, name+".app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", "moraina"), []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return app
}

// makeZip writes a zip holding the given .app bundles (name: executable
// body), as the release's macOS zip holds Moraina.app.
func makeZip(t *testing.T, apps map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "update.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range apps {
		h := &zip.FileHeader{Name: name + ".app/Contents/MacOS/moraina", Method: zip.Deflate}
		h.SetMode(0o755)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func bundleBody(t *testing.T, app string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(app, "Contents", "MacOS", "moraina"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// leftovers lists what replaceBundle left beside the bundle (keep).
func leftovers(t *testing.T, dir, keep string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Name() != keep {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestReplaceBundle(t *testing.T) {
	// The exchange in one step, and the two renames of volumes that
	// cannot exchange folders; in a plain folder and in one whose names
	// have spaces and non-ASCII letters (decomposed é included).
	for _, swap := range []string{"exchange", "renames"} {
		for _, names := range [][2]string{{"plain", "Moraina"}, {"Apps Ü 😀", "Moraina Te\u0301st"}} {
			t.Run(swap+"/"+names[1], func(t *testing.T) {
				if swap == "renames" {
					unsupported(t)
				}
				dir := filepath.Join(t.TempDir(), names[0])
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				testReplaceBundle(t, makeBundle(t, dir, names[1]))
			})
		}
	}
}

// unsupported makes swapDirs fail as on a volume without RENAME_SWAP.
func unsupported(t *testing.T) {
	t.Helper()
	orig := swapDirs
	swapDirs = func(string, string) error { return errSwapUnsupported }
	t.Cleanup(func() { swapDirs = orig })
}

func testReplaceBundle(t *testing.T, app string) {
	t.Helper()
	dir := filepath.Dir(app)
	zipPath := makeZip(t, map[string]string{"Moraina": "new"})
	var started string
	old, err := replaceBundle(app, zipPath, func(b string) error {
		started = b
		// The new bundle is in place when it is started.
		if got := bundleBody(t, b); got != "new" {
			t.Errorf("started a bundle holding %q", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if started != app {
		t.Errorf("started %q, want %q", started, app)
	}
	if got := bundleBody(t, app); got != "new" {
		t.Errorf("bundle holds %q after the update", got)
	}
	if fi, err := os.Stat(filepath.Join(app, "Contents", "MacOS", "moraina")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("the new executable is not executable: %v, %v", fi, err)
	}
	// The unpacking folder, beside the bundle (same volume), holds the
	// old bundle and is returned for removal at the next start.
	if len(old) != 1 || !strings.HasPrefix(filepath.Base(old[0]), ".moraina-update-") ||
		filepath.Dir(old[0]) != dir || !leftoverOf(app, old[0]) {
		t.Fatalf("returned %q", old)
	}
	entries, err := os.ReadDir(old[0])
	if err != nil || len(entries) != 1 {
		t.Fatalf("the unpacking folder holds %v, %v", entries, err)
	}
	if got := bundleBody(t, filepath.Join(old[0], entries[0].Name())); got != "old" {
		t.Errorf("the old bundle holds %q", got)
	}
	if l := leftovers(t, dir, filepath.Base(app)); len(l) != 1 {
		t.Errorf("beside the bundle: %q", l)
	}
}

// If the new bundle does not start, the old one goes back and nothing is
// left behind.
func TestReplaceBundleRollback(t *testing.T) {
	for _, swap := range []string{"exchange", "renames"} {
		t.Run(swap, func(t *testing.T) {
			if swap == "renames" {
				unsupported(t)
			}
			dir := t.TempDir()
			app := makeBundle(t, dir, "Moraina")
			zipPath := makeZip(t, map[string]string{"Moraina": "new"})
			errStart := errors.New("does not start")
			old, err := replaceBundle(app, zipPath, func(string) error { return errStart })
			if !errors.Is(err, errStart) || old != nil {
				t.Fatalf("replaceBundle = %q, %v; want the start error", old, err)
			}
			if got := bundleBody(t, app); got != "old" {
				t.Errorf("bundle holds %q after the rollback", got)
			}
			if l := leftovers(t, dir, "Moraina.app"); len(l) != 0 {
				t.Errorf("left behind: %q", l)
			}
		})
	}
}

// A bundle that cannot be moved (not writable, as one installed by
// another account) stays as it was.
func TestReplaceBundleNotWritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	dir := t.TempDir()
	app := makeBundle(t, dir, "Moraina")
	if err := os.Chmod(app, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(app, 0o755) })
	if err := bundleUnwritable(app); err == nil {
		t.Error("bundleUnwritable = nil for a read-only bundle folder")
	}
	started := false
	_, err := replaceBundle(app, makeZip(t, map[string]string{"Moraina": "new"}), func(string) error {
		started = true
		return nil
	})
	if err == nil || started {
		t.Fatalf("replaceBundle = %v, started %v; want an error", err, started)
	}
	if got := bundleBody(t, app); got != "old" {
		t.Errorf("bundle holds %q", got)
	}
	if l := leftovers(t, dir, "Moraina.app"); len(l) != 0 {
		t.Errorf("left behind: %q", l)
	}
}

// A translocated copy (a download opened in place) is not replaced, and
// the note says to move Moraina.
func TestBundleUnwritableTranslocated(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "AppTranslocation", "35A4A172-F1F2-4D4E-B32B-04087BE438AA", "d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	app := makeBundle(t, dir, "Moraina")
	err := bundleUnwritable(app)
	if !errors.Is(err, errTranslocated) {
		t.Errorf("bundleUnwritable = %v, want errTranslocated", err)
	}
	u := New(Config{
		Current: "1.0.0", OS: "darwin", Arch: "arm64", Dir: t.TempDir(), Key: make([]byte, 32),
		Install: Install{Kind: KindMacApp, Path: app, Unwritable: err},
	})
	rel := &Release{TagName: "v2.0.0", Assets: []Asset{
		{Name: "moraina-2.0.0-macos-universal.zip"}, {Name: SigName}, {Name: SumsName},
	}}
	if ok, note := u.canInstall(rel); ok || note != errTranslocated.Error() {
		t.Errorf("canInstall = %v, %q", ok, note)
	}
	if err := bundleUnwritable(makeBundle(t, t.TempDir(), "Moraina")); err != nil {
		t.Errorf("bundleUnwritable = %v for a writable bundle", err)
	}
}

// Unpacking folders an interrupted update left are removed once they are
// an hour old; nothing else beside the bundle is.
func TestSweepLeftovers(t *testing.T) {
	dir := t.TempDir()
	app := makeBundle(t, dir, "Moraina")
	stale, fresh := filepath.Join(dir, ".moraina-update-1"), filepath.Join(dir, ".moraina-update-2")
	other := filepath.Join(dir, "Other.app")
	for _, d := range []string{stale, fresh, other} {
		if err := os.MkdirAll(filepath.Join(d, "x.app"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	for _, d := range []string{stale, other} {
		if err := os.Chtimes(d, now.Add(-2*time.Hour), now.Add(-2*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	in := Install{Kind: KindMacApp, Path: app}
	sweepLeftovers(Install{Kind: KindMacApp, Path: app, Unwritable: errReadOnly}, now)
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("swept beside an unwritable bundle: %v", err)
	}
	sweepLeftovers(in, now)
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the stale unpacking folder is still there: %v", err)
	}
	for _, d := range []string{fresh, other, app} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("removed %s: %v", d, err)
		}
	}
}

// open(1) is waited for, so that a bundle LaunchServices cannot start
// is reported (and the old one put back).
func TestStartProcessOpenFails(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "Missing.app")
	if err := startProcess(openCmd, []string{"-n", missing, "--args", "x"}); err == nil {
		t.Error("startProcess(open) = nil for a missing bundle")
	}
}

// A zip without exactly one .app is refused before the bundle is touched.
func TestReplaceBundleRefusesOtherZips(t *testing.T) {
	for name, apps := range map[string]map[string]string{
		"two apps": {"Moraina": "new", "Other": "x"},
		"no app":   {},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			app := makeBundle(t, dir, "Moraina")
			started := false
			_, err := replaceBundle(app, makeZip(t, apps), func(string) error {
				started = true
				return nil
			})
			if err == nil || started {
				t.Fatalf("replaceBundle = %v, started %v; want an error", err, started)
			}
			if got := bundleBody(t, app); got != "old" {
				t.Errorf("bundle holds %q", got)
			}
			if l := leftovers(t, dir, "Moraina.app"); len(l) != 0 {
				t.Errorf("left behind: %q", l)
			}
		})
	}
}
