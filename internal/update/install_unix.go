//go:build unix && !darwin

package update

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// DetectInstall finds out how this copy of Moraina was installed: from an
// AppImage (which the AppImage runtime names in $APPIMAGE, with its mount
// in $APPDIR holding this exe), or else from a package or an archive,
// which Moraina does not replace itself.
func DetectInstall() Install {
	exe, err := os.Executable()
	if err != nil {
		return Install{Kind: KindPackage, Unwritable: err}
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if img := appImage(exe, os.Getenv); img != "" {
		return Install{Kind: KindAppImage, Path: img, Exe: exe, Unwritable: writable(filepath.Dir(img))}
	}
	return Install{Kind: KindPackage, Path: exe, Exe: exe}
}

// appImage returns the AppImage file exe runs from, or "".
func appImage(exe string, getenv func(string) string) string {
	img, dir := getenv("APPIMAGE"), getenv("APPDIR")
	if img == "" || dir == "" || !filepath.IsAbs(img) || !filepath.IsAbs(dir) {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	rel, err := filepath.Rel(dir, exe)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	if fi, err := os.Stat(img); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return filepath.Clean(img)
}

// installDirOK: the installer helper is only used on Windows.
func installDirOK(string) bool { return false }

// runInstaller is only used on Windows.
func runInstaller(string, string) error { return ErrNotReady }

// errSwapUnsupported: app bundles are only replaced on macOS.
var errSwapUnsupported = errors.New("exchanging folders is not supported here")

// swapDirs: app bundles are only replaced on macOS.
func swapDirs(string, string) error { return errSwapUnsupported }
