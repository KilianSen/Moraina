package integrate

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

var unixApp = App{Exe: "/opt/My Apps/moraina", Name: "Moraina", ID: "com.kiliansen.moraina"}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLinuxAutostart(t *testing.T) {
	cfg, data := t.TempDir(), t.TempDir()
	in := NewWith(unixApp, Options{GOOS: "linux", ConfigHome: cfg, DataHome: data})
	if err := in.SetAutostart(true); err != nil {
		t.Fatal(err)
	}
	got := read(t, filepath.Join(cfg, "autostart", "moraina.desktop"))
	if !strings.Contains(got, `Exec="/opt/My Apps/moraina" --tray`+"\n") || !strings.Contains(got, "Type=Application") {
		t.Fatalf("desktop entry:\n%s", got)
	}
	st, _ := in.Autostart()
	if !st.Installed || !st.Current {
		t.Fatalf("status %+v", st)
	}
	if err := in.SetAutostart(false); err != nil {
		t.Fatal(err)
	}
	if st, _ := in.Autostart(); st.Installed {
		t.Fatal("still installed")
	}
}

func TestLinuxContextMenu(t *testing.T) {
	cfg, data := t.TempDir(), t.TempDir()
	installed := map[string]bool{"nautilus": true, "dolphin": true}
	in := NewWith(unixApp, Options{
		GOOS: "linux", ConfigHome: cfg, DataHome: data,
		HasCommand: func(c string) bool { return installed[c] },
	})
	if err := in.SetContextMenu(true); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(data, "nautilus", "scripts", "Scan with Moraina")
	if got := read(t, script); !strings.Contains(got, `exec '/opt/My Apps/moraina' --scan "${1:-.}"`) {
		t.Fatalf("nautilus script:\n%s", got)
	}
	kf6 := filepath.Join(data, "kio", "servicemenus", "moraina.desktop")
	if got := read(t, kf6); !strings.Contains(got, `Exec="/opt/My Apps/moraina" --scan %f`) {
		t.Fatalf("service menu:\n%s", got)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(script); fi.Mode().Perm()&0o100 == 0 {
			t.Error("the nautilus script is not executable")
		}
	}
	if _, err := os.Stat(filepath.Join(data, "nemo")); err == nil {
		t.Error("nemo action written without nemo")
	}
	st, _ := in.ContextMenu()
	if !st.Installed || !st.Current || len(st.Where) != 3 {
		t.Fatalf("status %+v", st)
	}
	// A file of the same name that is not ours is left alone.
	foreign := filepath.Join(data, "nemo", "actions", "moraina.nemo_action")
	if err := writeFile(foreign, []byte("[Nemo Action]\nName=mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := in.SetContextMenu(false); err != nil {
		t.Fatal(err)
	}
	if st, _ := in.ContextMenu(); st.Installed {
		t.Fatalf("still installed: %+v", st)
	}
	if !exists(foreign) {
		t.Error("removed a file Moraina did not write")
	}
	none := NewWith(unixApp, Options{GOOS: "linux", ConfigHome: cfg, DataHome: t.TempDir(), HasCommand: func(string) bool { return false }})
	if err := none.SetContextMenu(true); err == nil {
		t.Error("installed without a file manager")
	}
}

func TestDesktopQuote(t *testing.T) {
	cases := map[string]string{
		"/usr/bin/moraina":   `"/usr/bin/moraina"`,
		`/a "b"/c`:           `"/a \\"b\\"/c"`,
		`/a$b/100%`:          `"/a\\$b/100%%"`,
		`/back\slash`:        `"/back\\\\slash"`,
		"/tick`s":            "\"/tick\\\\`s\"",
		"/opt/My Apps/app x": `"/opt/My Apps/app x"`,
		"/a\nExec=evil\r\tb": `"/a\nExec=evil\r\tb"`,
	}
	for in, want := range cases {
		if got := desktopQuote(in); got != want || strings.ContainsAny(got, "\n\r\t") {
			t.Errorf("desktopQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestMacAutostartAndQuickAction(t *testing.T) {
	home := t.TempDir()
	app := App{Exe: "/Applications/Moraina.app/Contents/MacOS/Moraina", Name: "Moraina", ID: "com.kiliansen.moraina"}
	in := NewWith(app, Options{GOOS: "darwin", Home: home})
	if err := in.SetAutostart(true); err != nil {
		t.Fatal(err)
	}
	plist := read(t, filepath.Join(home, "Library", "LaunchAgents", "com.kiliansen.moraina.plist"))
	for _, want := range []string{
		"<string>com.kiliansen.moraina</string>",
		"<string>/Applications/Moraina.app/Contents/MacOS/Moraina</string>",
		"<string>--tray</string>",
		"<key>RunAtLoad</key>\n\t<true/>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("launch agent lacks %q:\n%s", want, plist)
		}
	}
	if st, _ := in.Autostart(); !st.Installed || !st.Current {
		t.Fatalf("autostart status %+v", st)
	}
	if err := in.SetContextMenu(true); err != nil {
		t.Fatal(err)
	}
	wf := filepath.Join(home, "Library", "Services", "Scan with Moraina.workflow", "Contents")
	doc := read(t, filepath.Join(wf, "document.wflow"))
	if !strings.Contains(doc, "&apos;/Applications/Moraina.app/Contents/MacOS/Moraina&apos; --scan &quot;$f&quot;") {
		t.Errorf("workflow script:\n%s", doc)
	}
	if info := read(t, filepath.Join(wf, "Info.plist")); !strings.Contains(info, "<string>Scan with Moraina</string>") {
		t.Errorf("Info.plist:\n%s", info)
	}
	st, _ := in.ContextMenu()
	if !st.Installed || !st.Current || !slices.Contains(st.Where, filepath.Dir(wf)) {
		t.Fatalf("quick action status %+v", st)
	}
	if err := errors.Join(in.SetContextMenu(false), in.SetAutostart(false)); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Dir(wf)) || exists(filepath.Join(home, "Library", "LaunchAgents", "com.kiliansen.moraina.plist")) {
		t.Fatal("files left behind")
	}
}

func TestMacRefusesTranslocatedApp(t *testing.T) {
	home := t.TempDir()
	app := App{
		Exe:  "/private/var/folders/xy/abc/T/AppTranslocation/0F1E2D3C-4B5A-6978-8796-A5B4C3D2E1F0/d/Moraina.app/Contents/MacOS/moraina",
		Name: "Moraina", ID: "com.kiliansen.moraina",
	}
	in := NewWith(app, Options{GOOS: "darwin", Home: home})
	if err := in.SetAutostart(true); !errors.Is(err, errTranslocated) {
		t.Fatalf("autostart: %v", err)
	}
	if err := in.SetContextMenu(true); !errors.Is(err, errTranslocated) {
		t.Fatalf("context menu: %v", err)
	}
	if exists(filepath.Join(home, "Library")) {
		t.Fatal("wrote entries for a translocated copy")
	}
	st, _ := in.Autostart()
	if !strings.Contains(st.Note, "Applications") {
		t.Fatalf("note %q", st.Note)
	}
	// Turning off still works.
	if err := errors.Join(in.SetAutostart(false), in.SetContextMenu(false)); err != nil {
		t.Fatal(err)
	}
}

func TestUnsupported(t *testing.T) {
	in := NewWith(unixApp, Options{GOOS: "plan9"})
	if st, _ := in.Autostart(); st.Supported {
		t.Fatal("plan9 supported")
	}
	if in.SetContextMenu(true) == nil {
		t.Fatal("no error")
	}
}

// An executable whose path has characters that the files quote or escape
// still counts as current.
func TestCurrentWithOddPath(t *testing.T) {
	app := App{Exe: `/Users/o'neil/Apps & "Tools" $x/Moraina.app/Contents/MacOS/Moraina`, Name: "Moraina", ID: "com.kiliansen.moraina"}
	mac := NewWith(app, Options{GOOS: "darwin", Home: t.TempDir()})
	cfg, data := t.TempDir(), t.TempDir()
	linux := NewWith(app, Options{
		GOOS: "linux", ConfigHome: cfg, DataHome: data,
		HasCommand: func(string) bool { return true },
	})
	for name, in := range map[string]*Integrator{"darwin": mac, "linux": linux} {
		if err := errors.Join(in.SetAutostart(true), in.SetContextMenu(true)); err != nil {
			t.Fatal(err)
		}
		a, _ := in.Autostart()
		c, _ := in.ContextMenu()
		if !a.Installed || !a.Current || !c.Installed || !c.Current {
			t.Errorf("%s: autostart %+v, context menu %+v", name, a, c)
		}
	}
}
