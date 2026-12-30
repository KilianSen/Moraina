package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Moraina on the command line. The Linux packages install moraina and
// moraina-cli in /usr/bin; the Windows installer puts moraina-cli.exe and
// a moraina.exe launcher (which starts the moraina.exe above it) in a bin
// folder next to moraina.exe and can add that folder to the PATH. On macOS the .app
// carries moraina-cli in Contents/MacOS, and Settings › Integration links
// both into /usr/local/bin (InstallCommandLine), with an administrator
// prompt.

// cliBinDir is where macOS gets the links: on the PATH of every shell, and
// not managed by a package manager (Homebrew on Apple silicon uses
// /opt/homebrew).
const cliBinDir = "/usr/local/bin"

// cliName is the command-line tool's file name next to Moraina's.
const cliName = "moraina-cli"

// The states of a CLILink.
const (
	// linkInstalled: the link points at this copy of Moraina.
	linkInstalled = "installed"
	// linkOther: the link points into another Moraina.app.
	linkOther = "other"
	// linkElsewhere: the path is a file, or a link to something that is
	// not Moraina; it is left alone.
	linkElsewhere = "elsewhere"
	// linkMissing: there is nothing at the path.
	linkMissing = "missing"
)

// CommandLine describes Moraina on the command line, for the settings.
type CommandLine struct {
	// Supported: Moraina can link itself into Dir (macOS, Moraina.app).
	Supported bool `json:"supported"`
	// Dir is where the links go.
	Dir string `json:"dir,omitempty"`
	// Links lists the links, moraina and moraina-cli.
	Links []CLILink `json:"links"`
	// Note explains why the links cannot be made.
	Note string `json:"note,omitempty"`
	// PathChecked: OnPath was looked up (Windows).
	PathChecked bool `json:"pathChecked"`
	// OnPath: Moraina's folder is on the user's or the system's PATH, as
	// the installer's option adds it (Windows).
	OnPath bool `json:"onPath"`
}

// CLILink is one link in CommandLine.Dir.
type CLILink struct {
	// Name is the command, "moraina" or "moraina-cli".
	Name string `json:"name"`
	// Path is the link.
	Path string `json:"path"`
	// Target is what it should point to.
	Target string `json:"target"`
	// State is "installed", "other", "elsewhere" or "missing".
	State string `json:"state"`
	// Points is what the link points to now, if it is a link.
	Points string `json:"points,omitempty"`
}

// commandLineStatus reports Moraina on the command line for this
// executable.
func commandLineStatus() CommandLine {
	var c CommandLine
	switch {
	case runtime.GOOS == "windows":
		c.PathChecked, c.OnPath = exeOnPath()
	case runtime.GOOS == "darwin" && !serverMode:
		c = cliStatusFor(integrationExe(), cliBinDir)
	}
	return c
}

// cliStatusFor is commandLineStatus for the Moraina executable exe and
// the links in binDir.
func cliStatusFor(exe, binDir string) CommandLine {
	c := CommandLine{Dir: binDir}
	if bundleOf(exe) == "" {
		c.Note = "Only Moraina.app can do this."
		return c
	}
	// macOS runs an app opened from Downloads from a random read-only
	// copy at first (App Translocation): a link to it would break.
	if strings.Contains(exe, "/AppTranslocation/") {
		c.Note = "Move Moraina to Applications first, then open it from there."
		return c
	}
	cli := filepath.Join(filepath.Dir(exe), cliName)
	if fi, err := os.Stat(cli); err != nil || !fi.Mode().IsRegular() {
		c.Note = "This copy of Moraina has no " + cliName + "."
		return c
	}
	c.Supported = true
	for _, t := range [][2]string{{"moraina", exe}, {cliName, cli}} {
		l := CLILink{Name: t[0], Path: filepath.Join(binDir, t[0]), Target: t[1]}
		l.State, l.Points = linkState(l.Path, l.Target)
		c.Links = append(c.Links, l)
	}
	return c
}

// bundleOf returns the .app that exe is the program of
// (<app>/Contents/MacOS/<exe>), or "".
func bundleOf(exe string) string {
	macos := filepath.Dir(exe)
	contents := filepath.Dir(macos)
	app := filepath.Dir(contents)
	if filepath.Base(macos) != "MacOS" || filepath.Base(contents) != "Contents" ||
		!strings.HasSuffix(strings.ToLower(app), ".app") {
		return ""
	}
	return app
}

// linkState says what is at path, which should be a link to target, and
// what it points to if it is a link.
func linkState(path, target string) (state, points string) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return linkMissing, ""
	}
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return linkElsewhere, ""
	}
	dest, err := os.Readlink(path)
	if err != nil {
		return linkElsewhere, ""
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(path), dest)
	}
	switch {
	case filepath.Clean(dest) == filepath.Clean(target):
		return linkInstalled, dest
	case inMorainaApp(dest):
		return linkOther, dest
	default:
		return linkElsewhere, dest
	}
}

// inMorainaApp reports whether p is inside a Moraina.app (any copy: also
// "Moraina 2.app", in any case), below its Contents folder.
func inMorainaApp(p string) bool {
	parts := strings.FieldsFunc(filepath.ToSlash(filepath.Clean(p)), func(r rune) bool { return r == '/' })
	for i := 0; i+1 < len(parts); i++ {
		name := strings.ToLower(parts[i])
		if strings.HasPrefix(name, "moraina") && strings.HasSuffix(name, ".app") && parts[i+1] == "Contents" {
			return true
		}
	}
	return false
}

// installScript is the shell script that makes c's links, "" if they are
// all there. It refuses to replace what is not Moraina's.
func installScript(c CommandLine) (string, error) {
	var cmds []string
	for _, l := range c.Links {
		switch l.State {
		case linkInstalled:
			continue
		case linkElsewhere:
			return "", fmt.Errorf("%s is not Moraina's: remove it first", l.Path)
		}
		cmds = append(cmds, "/bin/ln -sfn "+shellQuote(l.Target)+" "+shellQuote(l.Path))
	}
	if len(cmds) == 0 {
		return "", nil
	}
	return strings.Join(append([]string{"/bin/mkdir -p " + shellQuote(c.Dir)}, cmds...), " && "), nil
}

// uninstallScript is the shell script that removes c's links that point
// into a Moraina.app, "" if there are none.
func uninstallScript(c CommandLine) string {
	var cmds []string
	for _, l := range c.Links {
		if l.State == linkInstalled || l.State == linkOther {
			cmds = append(cmds, "/bin/rm -f "+shellQuote(l.Path))
		}
	}
	return strings.Join(cmds, " && ")
}

// shellQuote quotes s for sh: in single quotes, each ' written as '\”.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// adminArgs are osascript's arguments to run the shell script with
// administrator rights, which shows macOS's password prompt
// (appleScriptString: notify.go).
func adminArgs(script string) []string {
	return []string{"-e", "do shell script " + appleScriptString(script) + " with administrator privileges"}
}

// InstallCommandLine links moraina and moraina-cli into /usr/local/bin
// (macOS; macOS asks for an administrator password). It returns the new
// status.
func (s *IntegrationService) InstallCommandLine() (IntegrationStatus, error) {
	if serverMode {
		return s.Status(), errServerMode
	}
	c := commandLineStatus()
	if !c.Supported {
		return s.Status(), errors.New(notAvailable(c))
	}
	script, err := installScript(c)
	if err == nil && script != "" {
		err = runAdmin(script)
	}
	return s.Status(), err
}

// UninstallCommandLine removes the links InstallCommandLine made (any
// that point into a Moraina.app). It returns the new status.
func (s *IntegrationService) UninstallCommandLine() (IntegrationStatus, error) {
	if serverMode {
		return s.Status(), errServerMode
	}
	c := commandLineStatus()
	if !c.Supported {
		return s.Status(), errors.New(notAvailable(c))
	}
	var err error
	if script := uninstallScript(c); script != "" {
		err = runAdmin(script)
	}
	return s.Status(), err
}

func notAvailable(c CommandLine) string {
	if c.Note != "" {
		return c.Note
	}
	return "Not available on this system."
}

// pathListHas reports whether the Windows PATH list names dir, ignoring
// case, quotes and a trailing backslash.
func pathListHas(list, dir string) bool {
	clean := func(p string) string {
		return strings.TrimRight(strings.Trim(strings.TrimSpace(p), `"`), `\/`)
	}
	want := clean(dir)
	if want == "" {
		return false
	}
	for e := range strings.SplitSeq(list, ";") {
		if strings.EqualFold(clean(e), want) {
			return true
		}
	}
	return false
}
