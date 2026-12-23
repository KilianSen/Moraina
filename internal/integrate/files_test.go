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

var unixApp = App{Exe: "/opt/Disk Vis/diskvis", Name: "DiskVis", ID: "com.kiliansen.diskvis"}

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
	got := read(t, filepath.Join(cfg, "autostart", "diskvis.desktop"))
	if !strings.Contains(got, `Exec="/opt/Disk Vis/diskvis" --tray`+"\n") || !strings.Contains(got, "Type=Application") {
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
	script := filepath.Join(data, "nautilus", "scripts", "Scan with DiskVis")
	if got := read(t, script); !strings.Contains(got, `exec '/opt/Disk Vis/diskvis' --scan "${1:-.}"`) {
		t.Fatalf("nautilus script:\n%s", got)
	}
	kf6 := filepath.Join(data, "kio", "servicemenus", "diskvis.desktop")
	if got := read(t, kf6); !strings.Contains(got, `Exec="/opt/Disk Vis/diskvis" --scan %f`) {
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
	foreign := filepath.Join(data, "nemo", "actions", "diskvis.nemo_action")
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
		t.Error("removed a file DiskVis did not write")
	}
	none := NewWith(unixApp, Options{GOOS: "linux", ConfigHome: cfg, DataHome: t.TempDir(), HasCommand: func(string) bool { return false }})
	if err := none.SetContextMenu(true); err == nil {
		t.Error("installed without a file manager")
	}
}

func TestDesktopQuote(t *testing.T) {
	cases := map[string]string{
		"/usr/bin/diskvis":    `"/usr/bin/diskvis"`,
		`/a "b"/c`:            `"/a \\"b\\"/c"`,
		`/a$b/100%`:           `"/a\\$b/100%%"`,
		`/back\slash`:         `"/back\\\\slash"`,
		"/tick`s":             "\"/tick\\\\`s\"",
		"/opt/Disk Vis/app x": `"/opt/Disk Vis/app x"`,
		"/a\nExec=evil\r\tb":  `"/a\nExec=evil\r\tb"`,
	}
	for in, want := range cases {
		if got := desktopQuote(in); got != want || strings.ContainsAny(got, "\n\r\t") {
			t.Errorf("desktopQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestMacAutostartAndQuickAction(t *testing.T) {
	home := t.TempDir()
	app := App{Exe: "/Applications/DiskVis.app/Contents/MacOS/DiskVis", Name: "DiskVis", ID: "com.kiliansen.diskvis"}
	in := NewWith(app, Options{GOOS: "darwin", Home: home})
	if err := in.SetAutostart(true); err != nil {
		t.Fatal(err)
	}
	plist := read(t, filepath.Join(home, "Library", "LaunchAgents", "com.kiliansen.diskvis.plist"))
	for _, want := range []string{
		"<string>com.kiliansen.diskvis</string>",
		"<string>/Applications/DiskVis.app/Contents/MacOS/DiskVis</string>",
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
	wf := filepath.Join(home, "Library", "Services", "Scan with DiskVis.workflow", "Contents")
	doc := read(t, filepath.Join(wf, "document.wflow"))
	if !strings.Contains(doc, "&apos;/Applications/DiskVis.app/Contents/MacOS/DiskVis&apos; --scan &quot;$f&quot;") {
		t.Errorf("workflow script:\n%s", doc)
	}
	if info := read(t, filepath.Join(wf, "Info.plist")); !strings.Contains(info, "<string>Scan with DiskVis</string>") {
		t.Errorf("Info.plist:\n%s", info)
	}
	st, _ := in.ContextMenu()
	if !st.Installed || !st.Current || !slices.Contains(st.Where, filepath.Dir(wf)) {
		t.Fatalf("quick action status %+v", st)
	}
	if err := errors.Join(in.SetContextMenu(false), in.SetAutostart(false)); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Dir(wf)) || exists(filepath.Join(home, "Library", "LaunchAgents", "com.kiliansen.diskvis.plist")) {
		t.Fatal("files left behind")
	}
}

func TestMacRefusesTranslocatedApp(t *testing.T) {
	home := t.TempDir()
	app := App{
		Exe:  "/private/var/folders/xy/abc/T/AppTranslocation/0F1E2D3C-4B5A-6978-8796-A5B4C3D2E1F0/d/DiskVis.app/Contents/MacOS/diskvis",
		Name: "DiskVis", ID: "com.kiliansen.diskvis",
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
