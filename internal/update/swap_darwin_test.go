package update

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeBundle creates <dir>/<name>.app with an executable that holds body.
func makeBundle(t *testing.T, dir, name, body string) string {
	t.Helper()
	app := filepath.Join(dir, name+".app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", "moraina"), []byte(body), 0o755); err != nil {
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

// leftovers lists what replaceBundle left beside the bundle.
func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Name() != "Moraina.app" {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestReplaceBundle(t *testing.T) {
	dir := t.TempDir()
	app := makeBundle(t, dir, "Moraina", "old")
	zipPath := makeZip(t, map[string]string{"Moraina": "new"})
	var started string
	old, err := replaceBundle(app, zipPath, func(b string) error {
		started = b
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
	// The old bundle and the unpack folder are returned for removal at
	// the next start, and are beside the bundle (same volume).
	if len(old) != 2 || !strings.HasPrefix(filepath.Base(old[0]), "Moraina.app.old-") ||
		!strings.HasPrefix(filepath.Base(old[1]), ".moraina-update-") {
		t.Fatalf("returned %q", old)
	}
	for _, p := range old {
		if filepath.Dir(p) != dir {
			t.Errorf("%s is not beside the bundle", p)
		}
	}
	if got := bundleBody(t, old[0]); got != "old" {
		t.Errorf("the old bundle holds %q", got)
	}
}

// If the new bundle does not start, the old one goes back and nothing is
// left behind.
func TestReplaceBundleRollback(t *testing.T) {
	dir := t.TempDir()
	app := makeBundle(t, dir, "Moraina", "old")
	zipPath := makeZip(t, map[string]string{"Moraina": "new"})
	errStart := errors.New("does not start")
	old, err := replaceBundle(app, zipPath, func(string) error { return errStart })
	if !errors.Is(err, errStart) || old != nil {
		t.Fatalf("replaceBundle = %q, %v; want the start error", old, err)
	}
	if got := bundleBody(t, app); got != "old" {
		t.Errorf("bundle holds %q after the rollback", got)
	}
	if l := leftovers(t, dir); len(l) != 0 {
		t.Errorf("left behind: %q", l)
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
			app := makeBundle(t, dir, "Moraina", "old")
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
			if l := leftovers(t, dir); len(l) != 0 {
				t.Errorf("left behind: %q", l)
			}
		})
	}
}
