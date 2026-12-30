package update

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Why a bundle macOS runs from a read-only place cannot be replaced: the
// note on the update says what to do instead of "read-only file system".
var (
	// errTranslocated: a quarantined app opened where it was downloaded
	// runs from a randomised read-only copy (App Translocation) until it
	// is moved, with Finder, to another folder.
	errTranslocated error = noteError("macOS runs this copy of Moraina from a temporary read-only location, as it was opened where it was downloaded. Move Moraina to the Applications folder and open it from there: then it can update itself.")
	// errReadOnly: a disk image or another read-only volume.
	errReadOnly error = noteError("Moraina runs from a read-only volume, such as its disk image. Copy it to the Applications folder and open it from there: then it can update itself.")
)

// DetectInstall finds the .app bundle this Moraina runs from
// (Moraina.app/Contents/MacOS/moraina). The bundle can be replaced if it
// and its folder are writable: /Applications usually is for an
// administrator, not for a standard user, and a bundle installed by
// another account (or root) is not.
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
	return Install{Kind: KindMacApp, Path: bundle, Exe: exe, Unwritable: bundleUnwritable(bundle)}
}

// bundleUnwritable says why the bundle cannot be replaced, nil if it can.
func bundleUnwritable(bundle string) error {
	if translocated(bundle) {
		return errTranslocated
	}
	err := writable(filepath.Dir(bundle))
	if err == nil {
		// The bundle folder moves into another folder when it is
		// replaced, which needs write access to it; a test file in it
		// would break its signature if it were left behind.
		err = unix.Access(bundle, unix.W_OK)
	}
	if errors.Is(err, syscall.EROFS) {
		return errReadOnly
	}
	return err
}

// translocated reports whether bundle is an App Translocation copy
// (/private/var/folders/…/AppTranslocation/<UUID>/d/Moraina.app).
func translocated(bundle string) bool {
	return strings.Contains(filepath.ToSlash(bundle), "/AppTranslocation/")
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

// errSwapUnsupported: the volume cannot exchange two folders in one step.
var errSwapUnsupported = errors.New("exchanging folders is not supported here")

// swapDirs exchanges the folders a and b, which are on the same volume, in
// one step (APFS and HFS+); tests replace it.
var swapDirs = exchangeDirs

func exchangeDirs(a, b string) error {
	err := unix.RenamexNp(a, b, unix.RENAME_SWAP)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL) {
		return errSwapUnsupported
	}
	if err != nil {
		return &os.LinkError{Op: "swap", Old: a, New: b, Err: err}
	}
	return nil
}

// installDirOK: the installer helper is only used on Windows.
func installDirOK(string) bool { return false }

// runInstaller is only used on Windows.
func runInstaller(string, string) error { return ErrNotReady }
