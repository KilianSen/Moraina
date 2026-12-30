package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeApp makes <dir>/Moraina.app with Moraina and, if cli, moraina-cli in
// Contents/MacOS, and returns Moraina's executable.
func fakeApp(t *testing.T, dir string, cli bool) string {
	t.Helper()
	macos := filepath.Join(dir, "Moraina.app", "Contents", "MacOS")
	if err := os.MkdirAll(macos, 0o750); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(macos, "moraina")
	names := []string{exe}
	if cli {
		names = append(names, filepath.Join(macos, cliName))
	}
	for _, n := range names {
		if err := os.WriteFile(n, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return exe
}

// symlink makes a link, or skips the test where links need rights the
// test does not have (Windows without developer mode).
func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot make symbolic links here: %v", err)
	}
}

func states(c CommandLine) []string {
	out := make([]string, 0, len(c.Links))
	for _, l := range c.Links {
		out = append(out, l.Name+"="+l.State)
	}
	return out
}

func TestCLIStatusNotABundle(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "moraina")
	if c := cliStatusFor(exe, dir); c.Supported || c.Note == "" {
		t.Fatalf("a plain executable: %+v", c)
	}
	if c := cliStatusFor(fakeApp(t, dir, false), dir); c.Supported || !strings.Contains(c.Note, cliName) {
		t.Fatalf("a bundle without %s: %+v", cliName, c)
	}
	if c := cliStatusFor("/private/var/folders/x/AppTranslocation/1/d/Moraina.app/Contents/MacOS/moraina", dir); c.Supported ||
		!strings.Contains(c.Note, "Applications") {
		t.Fatalf("translocated: %+v", c)
	}
}

func TestCLIStatusMissingAndForeign(t *testing.T) {
	root := t.TempDir()
	exe := fakeApp(t, root, true)
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	c := cliStatusFor(exe, bin)
	if !c.Supported || !slices.Equal(states(c), []string{"moraina=missing", "moraina-cli=missing"}) {
		t.Fatalf("nothing linked: %+v", c)
	}
	if c.Links[1].Target != filepath.Join(filepath.Dir(exe), cliName) {
		t.Fatalf("moraina-cli target %q", c.Links[1].Target)
	}
	// Someone else's moraina: a plain file.
	if err := os.WriteFile(filepath.Join(bin, "moraina"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c = cliStatusFor(exe, bin)
	if !slices.Equal(states(c), []string{"moraina=elsewhere", "moraina-cli=missing"}) {
		t.Fatalf("a foreign file: %v", states(c))
	}
	if _, err := installScript(c); err == nil {
		t.Fatal("installScript replaced a file that is not Moraina's")
	}
	if s := uninstallScript(c); s != "" {
		t.Fatalf("uninstallScript removes a foreign file: %q", s)
	}
}

func TestCLIStatusLinks(t *testing.T) {
	root := t.TempDir()
	exe := fakeApp(t, root, true)
	other := fakeApp(t, filepath.Join(root, "old"), true)
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	symlink(t, exe, filepath.Join(bin, "moraina"))
	symlink(t, filepath.Join(filepath.Dir(other), cliName), filepath.Join(bin, cliName))
	c := cliStatusFor(exe, bin)
	if !slices.Equal(states(c), []string{"moraina=installed", "moraina-cli=other"}) {
		t.Fatalf("links: %v", states(c))
	}
	script, err := installScript(c)
	if err != nil {
		t.Fatal(err)
	}
	// Only the link to the other copy is made again.
	if strings.Contains(script, shellQuote(filepath.Join(bin, "moraina"))) ||
		!strings.Contains(script, "/bin/ln -sfn "+shellQuote(c.Links[1].Target)+" "+shellQuote(c.Links[1].Path)) ||
		!strings.HasPrefix(script, "/bin/mkdir -p "+shellQuote(bin)+" && ") {
		t.Fatalf("install script %q", script)
	}
	if got := uninstallScript(c); got != "/bin/rm -f "+shellQuote(c.Links[0].Path)+" && /bin/rm -f "+shellQuote(c.Links[1].Path) {
		t.Fatalf("uninstall script %q", got)
	}

	// A link to something that is not Moraina.
	foreign := filepath.Join(root, "tool")
	if err := os.WriteFile(foreign, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(bin, cliName)); err != nil {
		t.Fatal(err)
	}
	symlink(t, foreign, filepath.Join(bin, cliName))
	c = cliStatusFor(exe, bin)
	if !slices.Equal(states(c), []string{"moraina=installed", "moraina-cli=elsewhere"}) || c.Links[1].Points != foreign {
		t.Fatalf("foreign link: %+v", c.Links)
	}
	if got := uninstallScript(c); strings.Contains(got, cliName) {
		t.Fatalf("uninstall removes a foreign link: %q", got)
	}

	// All installed: nothing to do.
	if err := os.Remove(filepath.Join(bin, cliName)); err != nil {
		t.Fatal(err)
	}
	symlink(t, c.Links[1].Target, filepath.Join(bin, cliName))
	if script, err := installScript(cliStatusFor(exe, bin)); err != nil || script != "" {
		t.Fatalf("all installed: %q, %v", script, err)
	}
}

func TestBundleOf(t *testing.T) {
	cases := map[string]string{
		"/Applications/Moraina.app/Contents/MacOS/moraina":   "/Applications/Moraina.app",
		"/Applications/moraina 2.APP/Contents/MacOS/moraina": "/Applications/moraina 2.APP",
		"/usr/local/bin/moraina":                             "",
		"/Applications/Moraina/Contents/MacOS/moraina":       "",
		"/Applications/Moraina.app/Contents/Resources/x":     "",
	}
	for exe, want := range cases {
		if got := filepath.ToSlash(bundleOf(filepath.FromSlash(exe))); got != want {
			t.Errorf("bundleOf(%q) = %q, want %q", exe, got, want)
		}
	}
}

func TestInMorainaApp(t *testing.T) {
	for p, want := range map[string]bool{
		"/Applications/Moraina.app/Contents/MacOS/moraina-cli":     true,
		"/Users/me/Downloads/Moraina 2.app/Contents/MacOS/moraina": true,
		"/Applications/moraina.app/Contents/MacOS/moraina":         true,
		"/Applications/Other.app/Contents/MacOS/moraina":           false,
		"/opt/homebrew/bin/moraina":                                false,
		"/Applications/Moraina.app":                                false,
	} {
		if got := inMorainaApp(filepath.FromSlash(p)); got != want {
			t.Errorf("inMorainaApp(%q) = %v", p, got)
		}
	}
}

func TestQuoting(t *testing.T) {
	if got, want := shellQuote(`/Users/o'neil/My "Apps"/Moraina.app`), `'/Users/o'\''neil/My "Apps"/Moraina.app'`; got != want {
		t.Errorf("shellQuote = %s, want %s", got, want)
	}
	if got, want := appleScriptString(`a\b "c" 'd'`), `"a\\b \"c\" 'd'"`; got != want {
		t.Errorf("appleScriptString = %s, want %s", got, want)
	}
	script := "/bin/ln -sfn " + shellQuote(`/Apps/x"y\z.app`) + " '/usr/local/bin/moraina'"
	args := adminArgs(script)
	want := `do shell script "/bin/ln -sfn '/Apps/x\"y\\z.app' '/usr/local/bin/moraina'" with administrator privileges`
	if len(args) != 2 || args[0] != "-e" || args[1] != want {
		t.Errorf("adminArgs = %q, want -e %q", args, want)
	}
}

func TestPathListHas(t *testing.T) {
	const dir = `C:\Program Files\KilianSen\Moraina`
	for list, want := range map[string]bool{
		`C:\Windows;C:\Program Files\KilianSen\Moraina\;C:\x`: true,
		`C:\Windows;"c:\program files\kiliansen\moraina"`:     true,
		`C:\Windows;C:\Program Files\KilianSen\Moraina2`:      false,
		`;;`: false,
	} {
		if got := pathListHas(list, dir); got != want {
			t.Errorf("pathListHas(%q) = %v", list, got)
		}
	}
	if pathListHas(`;;`, ``) {
		t.Error("an empty folder is on the PATH")
	}
}
