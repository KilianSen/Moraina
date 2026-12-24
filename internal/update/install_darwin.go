package update

import (
	"os"
	"path/filepath"
	"strings"
)

// DetectInstall finds the .app bundle this DiskVis runs from
// (DiskVis.app/Contents/MacOS/diskvis). The bundle can be replaced if its
// folder is writable: /Applications usually is for an administrator, not
// for a standard user.
func DetectInstall() Install {
	exe, err := os.Executable()
	if err != nil {
		return Install{Kind: KindPackage, Unwritable: err}
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	bundle := bundleOf(exe)
	if bundle == "" {
		return Install{Kind: KindPackage, Path: exe, Exe: exe}
	}
	unwritable := writable(filepath.Dir(bundle))
	if unwritable == nil {
		unwritable = writable(filepath.Join(bundle, "Contents"))
	}
	return Install{Kind: KindMacApp, Path: bundle, Exe: exe, Unwritable: unwritable}
}

// bundleOf returns the .app bundle exe is the main program of, or "".
func bundleOf(exe string) string {
	macos := filepath.Dir(exe)
	contents := filepath.Dir(macos)
	bundle := filepath.Dir(contents)
	if filepath.Base(macos) != "MacOS" || filepath.Base(contents) != "Contents" ||
		!strings.HasSuffix(bundle, ".app") {
		return ""
	}
	return bundle
}

// installDirOK: the installer helper is only used on Windows.
func installDirOK(string) bool { return false }

// runInstaller is only used on Windows.
func runInstaller(string, string) error { return ErrNotReady }
