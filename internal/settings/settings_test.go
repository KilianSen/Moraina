package settings

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func abs(t *testing.T, parts ...string) string {
	t.Helper()
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

func TestMissingFileGivesDefaults(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), FileName))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Get(); !reflect.DeepEqual(got, Defaults()) {
		t.Fatalf("got %+v, want defaults", got)
	}
	if d := Defaults(); !reflect.DeepEqual(Normalize(d), d) {
		t.Fatal("the defaults are not normalized")
	}
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", FileName)
	s, _ := Open(path)
	want := Defaults()
	want.Scan.Exclude = []string{"node_modules", "*.tmp", abs(t, "backup")}
	want.Scan.Workers = 4
	want.Scan.FollowLinks = true
	want.Display.Theme = ThemeDark
	want.Display.Units = UnitsDecimal
	want.Cleanup.StaleMonths = 12
	want.Cleanup.DisabledRules = []string{"node-modules"}
	want.FileActions.Protected = []string{abs(t, "keep")}
	want.Treemap.Coloring = ColorByAge
	got, err := s.Set(want)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Set returned %+v, want %+v", got, want)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Get(); !reflect.DeepEqual(got, want) {
		t.Fatalf("reloaded %+v, want %+v", got, want)
	}
}

func TestInvalidValuesFallBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	data := `{
		"version": 1,
		"scan": {"workers": 999, "skipCloud": "yes", "exclude": ["", "  a  ", "a", "rel/path", 5]},
		"display": {"theme": "neon", "sizeMode": "alloc", "units": 3, "density": "compact"},
		"cleanup": {"staleMonths": -2, "ignored": ["relative", null]},
		"fileActions": "nope",
		"elevation": {"offer": "always"}
	}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, d := s.Get(), Defaults()
	if got.Scan.Workers != MaxWorkers {
		t.Errorf("workers = %d, want clamped to %d", got.Scan.Workers, MaxWorkers)
	}
	if !got.Scan.SkipCloud {
		t.Error("skipCloud of the wrong type should keep its default (true)")
	}
	// An array with a number in it cannot be read as []string: default.
	if len(got.Scan.Exclude) != 0 {
		t.Errorf("exclude = %q, want the default (empty)", got.Scan.Exclude)
	}
	if got.Display.Theme != d.Display.Theme || got.Display.Units != d.Display.Units {
		t.Errorf("display = %+v, want default theme and units", got.Display)
	}
	if got.Display.SizeMode != SizeOnDisk || got.Display.Density != DensityCompact {
		t.Errorf("valid values were lost: %+v", got.Display)
	}
	if got.Cleanup.StaleMonths != defaultStale {
		t.Errorf("staleMonths = %d", got.Cleanup.StaleMonths)
	}
	if !reflect.DeepEqual(got.FileActions, d.FileActions) || got.Elevation != d.Elevation {
		t.Errorf("got %+v %+v, want defaults", got.FileActions, got.Elevation)
	}
}

func TestNormalizeLists(t *testing.T) {
	s := Defaults()
	s.Scan.Exclude = []string{" node_modules ", "node_modules", "", "dir/sub", abs(t, "x")}
	s.FileActions.Protected = []string{abs(t, "a", "..", "b"), "relative"}
	s.Scan.Workers = -3
	s.Scan.LastPath = "relative"
	n := Normalize(s)
	if want := []string{"node_modules", abs(t, "x")}; !slices.Equal(n.Scan.Exclude, want) {
		t.Errorf("exclude = %q, want %q", n.Scan.Exclude, want)
	}
	if want := []string{abs(t, "b")}; !slices.Equal(n.FileActions.Protected, want) {
		t.Errorf("protected = %q, want %q", n.FileActions.Protected, want)
	}
	if n.Scan.Workers != 0 || n.Scan.LastPath != "" {
		t.Errorf("workers %d, last path %q", n.Scan.Workers, n.Scan.LastPath)
	}
	long := make([]string, maxListLen+10)
	for i := range long {
		long[i] = strings.Repeat("x", i+1)
	}
	s.Scan.Exclude = long
	if n := Normalize(s); len(n.Scan.Exclude) != maxListLen {
		t.Errorf("kept %d entries, want %d", len(n.Scan.Exclude), maxListLen)
	}
}

func TestUnknownKeysAreKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	data := `{"version": 3, "treemap": {"colours": "age"}, "integration": {"tray": true, "future": 2}, "display": {"theme": "dark", "future": 1}}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Get().Display.Theme != ThemeDark {
		t.Fatal("known key not read")
	}
	if _, err := s.Update(func(v *Settings) { v.Display.Units = UnitsDecimal }); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["version"] != float64(3) {
		t.Errorf("version = %v, want the newer file's 3 kept", m["version"])
	}
	if tm, _ := m["treemap"].(map[string]any); tm["colours"] != "age" {
		t.Errorf("unknown section lost: %v", m["treemap"])
	}
	if in, _ := m["integration"].(map[string]any); in["tray"] != true || in["future"] != float64(2) {
		t.Errorf("integration = %v", m["integration"])
	}
	disp, _ := m["display"].(map[string]any)
	if disp["future"] != float64(1) || disp["units"] != "decimal" || disp["theme"] != "dark" {
		t.Errorf("display = %v", disp)
	}
}

func TestByteOrderMark(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, []byte("\xef\xbb\xbf{\"display\": {\"theme\": \"light\"}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil || s.Get().Display.Theme != ThemeLight {
		t.Fatalf("theme %q, %v", s.Get().Display.Theme, err)
	}
}

func TestBrokenFileIsBackedUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err == nil {
		t.Fatal("no error for a broken file")
	}
	if !reflect.DeepEqual(s.Get(), Defaults()) {
		t.Fatal("broken file did not give the defaults")
	}
	if _, err := s.Reset(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path + ".bad"); err != nil || string(b) != "{not json" {
		t.Fatalf("backup = %q, %v", b, err)
	}
	if _, err := Open(path); err != nil {
		t.Fatalf("the new file does not load: %v", err)
	}
}

func TestAtomicWriteLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(path, []byte(`{"version":1,"x":1}`)); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("left behind: %v", entries)
	}
	// A folder where the file should go: the write fails and the
	// temporary file is removed.
	bad := filepath.Join(dir, "isdir")
	if err := os.Mkdir(bad, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(bad, []byte("x")); err == nil {
		t.Fatal("writing over a directory succeeded")
	}
	entries, _ = os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("left behind: %v", entries)
	}
}

func TestSetKeepsLastPathAndResetKeepsIt(t *testing.T) {
	s, _ := Open("")
	last := abs(t, "scanned")
	if _, err := s.Update(func(v *Settings) { v.Scan.LastPath = last }); err != nil {
		t.Fatal(err)
	}
	v := Defaults()
	v.Scan.LastPath = abs(t, "other")
	got, _ := s.Set(v)
	if got.Scan.LastPath != last {
		t.Errorf("Set changed the last path to %q", got.Scan.LastPath)
	}
	got, _ = s.Reset()
	if got.Scan.LastPath != last {
		t.Errorf("Reset dropped the last path: %q", got.Scan.LastPath)
	}
}

func TestGetReturnsCopy(t *testing.T) {
	s, _ := Open("")
	_, _ = s.Update(func(v *Settings) { v.Scan.Exclude = []string{"a"} })
	g := s.Get()
	g.Scan.Exclude[0] = "changed"
	if s.Get().Scan.Exclude[0] != "a" {
		t.Fatal("Get shares its slices with the store")
	}
}

func TestConfigDirOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MORAINA_CONFIG_DIR", dir)
	p, err := DefaultPath()
	if err != nil || p != filepath.Join(dir, FileName) {
		t.Fatalf("DefaultPath = %q, %v", p, err)
	}
}

func TestTreemapColoring(t *testing.T) {
	if Defaults().Treemap.Coloring != ColorByFolder {
		t.Fatal("default coloring")
	}
	for in, want := range map[TreemapColoring]TreemapColoring{
		ColorByAge: ColorByAge, ColorByType: ColorByType, "rainbow": ColorByFolder, "": ColorByFolder,
	} {
		s := Defaults()
		s.Treemap.Coloring = in
		if got := Normalize(s).Treemap.Coloring; got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeIntegration(t *testing.T) {
	in := Defaults()
	if in.Integration.Tray || in.Integration.Alerts || in.Integration.HealthAlerts || in.Integration.HistoryMinutes != 0 ||
		in.Integration.AlertPercent != 10 || in.Integration.AlertGB != 10 {
		t.Fatalf("defaults: %+v", in.Integration)
	}
	in.Integration = Integration{
		CloseToTray:    true, // without the tray
		HistoryMinutes: 30,
		AlertPercent:   500,
		AlertGB:        -1,
		Drives: []DriveAlert{
			{Path: abs(t, "data"), Percent: 0, GB: 5},
			{Path: abs(t, "data"), Off: true}, // duplicate
			{Path: "relative"},
			{Path: abs(t), Off: true, Percent: 3},
		},
	}
	got := Normalize(in).Integration
	if got.CloseToTray {
		t.Error("close to tray kept without the tray")
	}
	if got.HistoryMinutes != 60 {
		t.Errorf("interval %d, want 60", got.HistoryMinutes)
	}
	if got.AlertPercent != MaxAlertPercent || got.AlertGB != 0 {
		t.Errorf("thresholds %d%% %d GB", got.AlertPercent, got.AlertGB)
	}
	want := []DriveAlert{
		{Path: abs(t, "data"), Percent: MaxAlertPercent, GB: 5},
		{Path: abs(t), Off: true, Percent: 3},
	}
	if !reflect.DeepEqual(got.Drives, want) {
		t.Errorf("drives %+v, want %+v", got.Drives, want)
	}
	in.Integration = Integration{Tray: true, CloseToTray: true, HistoryMinutes: 15, HealthAlerts: true}
	if got := Normalize(in).Integration; !got.CloseToTray || got.HistoryMinutes != 15 || got.Drives == nil || !got.HealthAlerts {
		t.Errorf("valid values changed: %+v", got)
	}
}

func TestDuplicatesMinSize(t *testing.T) {
	if got := Defaults().Duplicates.MinSize; got != 1<<20 {
		t.Errorf("default minSize = %d, want 1 MiB", got)
	}
	for in, want := range map[int64]int64{0: DefaultDupMinSize, -5: DefaultDupMinSize, 1: 1, 1 << 50: MaxDupMinSize} {
		s := Defaults()
		s.Duplicates.MinSize = in
		if got := Normalize(s).Duplicates.MinSize; got != want {
			t.Errorf("Normalize(minSize %d) = %d, want %d", in, got, want)
		}
	}
}

func TestUpdatesMode(t *testing.T) {
	if got := Defaults().Updates.Mode; got != UpdatesAuto {
		t.Errorf("default mode %q", got)
	}
	for in, want := range map[UpdateMode]UpdateMode{
		"": UpdatesAuto, "bogus": UpdatesAuto, UpdatesNotify: UpdatesNotify, UpdatesOff: UpdatesOff,
	} {
		s := Defaults()
		s.Updates.Mode = in
		if got := Normalize(s).Updates.Mode; got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
	// A settings file from before the updates section gets the default.
	s, _, _, err := Decode([]byte(`{"version":1,"display":{"theme":"dark"}}`))
	if err != nil || s.Updates.Mode != UpdatesAuto {
		t.Errorf("old file: %q, %v", s.Updates.Mode, err)
	}
}

func TestHealthAlertsDecode(t *testing.T) {
	got, _, _, err := Decode([]byte(`{"integration":{"healthAlerts":true,"alerts":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Integration.HealthAlerts || !got.Integration.Alerts {
		t.Errorf("healthAlerts not read: %+v", got.Integration)
	}
	got, _, _, _ = Decode([]byte(`{"integration":{"healthAlerts":"yes"}}`))
	if got.Integration.HealthAlerts {
		t.Error("a value of the wrong type turned health alerts on")
	}
}

// WriteAtomicFunc streams to the file; if the writer fails, the file is
// left as it was and no temporary file stays behind.
func TestWriteAtomicFunc(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.csv")
	if err := WriteAtomicFunc(path, func(w io.Writer) error {
		for range 1000 {
			if _, err := io.WriteString(w, "a line of a large report\n"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() != 25_000 {
		t.Fatalf("written: %v, %v", fi, err)
	}
	boom := errors.New("boom")
	if err := WriteAtomicFunc(path, func(w io.Writer) error {
		_, _ = io.WriteString(w, "half")
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() != 25_000 {
		t.Errorf("after a failed write: %v, %v", fi, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
}

// Two Moraina processes on one settings file (a normal one and one running
// as administrator): neither undoes what the other saved since it read
// the file, whether it changes one setting or saves the whole dialog.
func TestTwoStoresOnOneFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// B changes the theme through the settings dialog.
	bv := b.Get()
	bv.Display.Theme = ThemeDark
	if _, err := b.Set(bv); err != nil {
		t.Fatal(err)
	}
	// A, which read the file before, starts a scan.
	last := abs(t, "scanned")
	got, err := a.Update(func(v *Settings) { v.Scan.LastPath = last })
	if err != nil {
		t.Fatal(err)
	}
	if got.Display.Theme != ThemeDark {
		t.Errorf("A's settings after its update: theme %q", got.Display.Theme)
	}
	// A saves its dialog, with its own (stale) theme and new units.
	av := a.Get()
	av.Display.Theme = ThemeSystem // what A's dialog showed before
	av.Display.Units = UnitsDecimal
	stale := a.Get()
	stale.Display.Theme = ThemeSystem
	a.mu.Lock()
	a.cur = stale // as if A had never seen B's change
	a.mu.Unlock()
	if _, err := a.Set(av); err != nil {
		t.Fatal(err)
	}
	c, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	v := c.Get()
	if v.Display.Theme != ThemeDark || v.Scan.LastPath != last || v.Display.Units != UnitsDecimal {
		t.Errorf("file holds theme %q, last path %q, units %q", v.Display.Theme, v.Scan.LastPath, v.Display.Units)
	}
	// B, still showing its old units, changes the theme again: A's units
	// stay, as B did not change them.
	bv = b.Get()
	bv.Display.Theme = ThemeLight
	if got, _ := b.Set(bv); got.Display.Theme != ThemeLight || got.Display.Units != UnitsDecimal || got.Scan.LastPath != last {
		t.Errorf("B's settings: %+v, last path %q", got.Display, got.Scan.LastPath)
	}
}

func TestNormalizeColumns(t *testing.T) {
	s := Defaults()
	s.Display.Columns = []string{"owner", "bogus", "folders", "owner"}
	got := Normalize(s).Display.Columns
	if !slices.Equal(got, []string{"folders", "owner"}) {
		t.Errorf("columns = %v, want [folders owner]: known ones, once, in TreeColumns order", got)
	}
	s.Display.Columns = nil
	if got := Normalize(s).Display.Columns; got == nil || len(got) != 0 {
		t.Errorf("no columns = %#v, want an empty list (JSON [])", got)
	}
}

func TestHealthLimits(t *testing.T) {
	d := Defaults().Integration.Health
	if d.TempHDD != 0 || d.TempSSD != 0 || d.WearPercent != DefaultHealthWear || !d.NewSectors || d.VerdictChange {
		t.Fatalf("defaults: %+v", d)
	}
	// A file from before the limits keeps the defaults; the new-sector
	// alerts stay on.
	got, _, _, err := Decode([]byte(`{"integration":{"healthAlerts":true}}`))
	if err != nil || got.Integration.Health != d {
		t.Fatalf("old file: %+v, %v", got.Integration.Health, err)
	}
	got, _, _, _ = Decode([]byte(`{"integration":{"health":{"tempHDD":5,"tempSSD":200,"wearPercent":0,"newSectors":false,"verdictChange":true}}}`))
	want := HealthLimits{TempHDD: MinHealthTemp, TempSSD: MaxHealthTemp, WearPercent: DefaultHealthWear, VerdictChange: true}
	if got.Integration.Health != want {
		t.Errorf("clamped: %+v, want %+v", got.Integration.Health, want)
	}
	s := Defaults()
	s.Integration.Health = HealthLimits{TempHDD: -3, TempSSD: 55, WearPercent: 3}
	if h := Normalize(s).Integration.Health; h.TempHDD != 0 || h.TempSSD != 55 || h.WearPercent != MinHealthWear {
		t.Errorf("normalized: %+v", h)
	}
}
