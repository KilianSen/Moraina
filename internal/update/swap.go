package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"moraina/internal/appenv"
)

// Command-line flags of the updated Moraina and of the installer helper.
const (
	// WaitFlag (--wait-pid=<pid>) makes Moraina wait for the process that
	// started it to exit before it starts: the old instance holds the
	// single instance lock (and, for the installer, the exe) until then.
	WaitFlag = "--wait-pid"
	// HelperFlag, as the first argument, runs Moraina as the installer
	// helper (RunHelper) instead of the app.
	HelperFlag = "--update-helper"
)

// replaceFile replaces the file at target (a portable exe or an AppImage)
// with staged, then calls start. The new file is first copied next to
// target (staged may be on another volume) and verified there; target is
// renamed aside (a running exe can be renamed, but not overwritten, on
// Windows) and the new one renamed into its place, so that target is
// always either the old or the new file. If start fails the old file goes
// back. It returns the old file, to be removed at the next start.
//
// The new file is created with a fresh name (O_EXCL), so that a link
// planted in a folder other accounts can write to is never written
// through; the old one is renamed to a fresh name too.
func replaceFile(target, staged string, want [32]byte, start func() error) ([]string, error) {
	fi, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	dir, base := filepath.Dir(target), filepath.Base(target)
	out, err := os.CreateTemp(dir, "."+base+".new-*")
	if err != nil {
		return nil, err
	}
	next := out.Name()
	if err := copyInto(out, staged, fi.Mode().Perm()|0o500); err != nil {
		_ = os.Remove(next)
		return nil, err
	}
	if err := VerifyFile(next, want); err != nil {
		_ = os.Remove(next)
		return nil, err
	}
	old := filepath.Join(dir, "."+base+".old-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err := os.Rename(target, old); err != nil {
		_ = os.Remove(next)
		return nil, err
	}
	if err := os.Rename(next, target); err != nil {
		_ = os.Rename(old, target)
		_ = os.Remove(next)
		return nil, err
	}
	if err := start(); err != nil {
		// Put the old file back: this instance goes on running.
		_ = os.Rename(target, next)
		_ = os.Rename(old, target)
		_ = os.Remove(next)
		return nil, err
	}
	return []string{old}, nil
}

// replaceBundle replaces the macOS app bundle at bundle with the .app in
// the verified zip, then calls start with it. The zip is unpacked with
// ditto (which keeps the bundle's symbolic links, modes and extended
// attributes) into a folder beside the bundle, on the same volume, and the
// quarantine attribute is cleared on the new bundle only, which was
// verified. The two bundles are then exchanged in one step (renamex_np
// RENAME_SWAP), so that bundle is always a complete app even if Moraina is
// stopped half-way, and the old one ends up in the unpacking folder; where
// the volume cannot exchange them, the old bundle is moved into that
// folder and the new one renamed into its place. If start fails the old
// bundle goes back. It returns the unpacking folder, to be removed at the
// next start (sweepLeftovers removes one an interrupted update left).
func replaceBundle(bundle, zipPath string, start func(bundle string) error) ([]string, error) {
	tmp, err := os.MkdirTemp(filepath.Dir(bundle), ".moraina-update-*")
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(tmp)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	//nolint:gosec // a fixed program; the paths are ours and passed as arguments
	if out, err := exec.CommandContext(ctx, "/usr/bin/ditto", "-x", "-k", zipPath, tmp).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("unpacking the update: %w: %s", err, strings.TrimSpace(string(out)))
	}
	fresh, err := findApp(tmp)
	if err != nil {
		return nil, err
	}
	//nolint:gosec // a fixed program; the path is the verified bundle we just unpacked
	_ = exec.CommandContext(ctx, "/usr/bin/xattr", "-dr", "com.apple.quarantine", fresh).Run()
	// exchange swaps the bundles; after it the old one is at fresh.
	exchange := func() error { return swapDirs(fresh, bundle) }
	if err := exchange(); errors.Is(err, errSwapUnsupported) {
		// Two renames: for a moment there is no bundle at all.
		aside := filepath.Join(tmp, "old-"+filepath.Base(bundle))
		exchange = func() error {
			if err := os.Rename(bundle, aside); err != nil {
				return err
			}
			if err := os.Rename(fresh, bundle); err != nil {
				_ = os.Rename(aside, bundle)
				return err
			}
			fresh, aside = aside, fresh
			return nil
		}
		if err := exchange(); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if err := start(bundle); err != nil {
		// Put the old bundle back: this instance goes on running.
		if berr := exchange(); berr != nil {
			// The new bundle stays: it is complete, it just did not
			// start. The unpacking folder may hold the old one.
			ok = true
			return nil, errors.Join(err, fmt.Errorf("putting the old version back: %w", berr))
		}
		return nil, err
	}
	ok = true
	return []string{tmp}, nil
}

// findApp returns the one .app bundle at the top of dir.
func findApp(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var apps []string
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(e.Name(), ".app") {
			apps = append(apps, filepath.Join(dir, e.Name()))
		}
	}
	if len(apps) != 1 {
		return "", errors.New("the update does not hold exactly one app bundle")
	}
	return apps[0], nil
}

// copyFile copies src to dst (replacing it) with mode perm.
func copyFile(src, dst string, perm os.FileMode) error {
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm) //nolint:gosec // a path we chose
	if err != nil {
		return err
	}
	return copyInto(out, src, perm)
}

// copyInto copies src into the open file out, sets its mode to perm
// (through the handle, not the path) and closes it.
func copyInto(out *os.File, src string, perm os.FileMode) error {
	in, err := os.Open(src) //nolint:gosec // our own downloaded or running file
	if err != nil {
		_ = out.Close()
		return err
	}
	defer func() { _ = in.Close() }()
	_, cerr := io.Copy(out, in)
	merr := out.Chmod(perm)
	serr := out.Sync()
	return errors.Join(cerr, merr, serr, out.Close())
}

// writeAtomic writes data to path through a temporary file and a rename.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	if err := errors.Join(werr, tmp.Close()); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// openCmd is open(1), which starts an updated app bundle.
const openCmd = "/usr/bin/open"

// startProcess starts path with args and does not wait for it. A new
// AppImage gets the session's environment, not the one the old AppImage
// set up (its variables point into the old one's mount). open(1) is waited
// for: it ends as soon as LaunchServices has started the app, and fails if
// it could not (a damaged bundle, a macOS too old for it), so that the old
// bundle can go back.
func startProcess(path string, args []string) error {
	if path == openCmd {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // open(1) with our bundle
		cmd.Env = appenv.ForChild()
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("starting the new version: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	cmd := exec.CommandContext(context.Background(), path, args...) //nolint:gosec // our own exe
	cmd.Dir = filepath.Dir(path)
	cmd.Env = appenv.ForChild()
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// writable reports why a new file cannot be created in dir, nil if it can.
func writable(dir string) error {
	f, err := os.CreateTemp(dir, ".moraina-write-test-*")
	if err != nil {
		if pe, ok := errors.AsType[*os.PathError](err); ok {
			return pe.Err
		}
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}
