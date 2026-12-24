// Package fsutil holds small file system helpers several packages share:
// a lock that two Moraina processes writing the same file in the config
// folder take, and the permissions of files saved where the user chose.
package fsutil

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// How long Lock waits for another process to let go of a lock.
const (
	lockWait  = 5 * time.Second
	lockRetry = 10 * time.Millisecond
)

// Lock takes an exclusive lock on path+".lock", which other Moraina
// processes about to rewrite path take too, and returns the function that
// releases it. Locks are only held for the moment a file is read and
// written. If the lock cannot be had in a few seconds (or at all: an
// unwritable folder), Lock goes ahead without it rather than hang; the
// files it guards are written atomically either way.
func Lock(path string) (release func()) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return func() {}
	}
	f, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // G304: next to our own file in the config folder
	if err != nil {
		return func() {}
	}
	deadline := time.Now().Add(lockWait)
	for {
		ok, err := tryLock(f)
		if ok {
			return func() {
				unlockFile(f)
				_ = f.Close()
			}
		}
		if err != nil || time.Now().After(deadline) {
			_ = f.Close()
			return func() {}
		}
		time.Sleep(lockRetry)
	}
}

// SaveMode is the mode a file saved to dest where the user chose should
// get: that of the file it replaces, else what the umask leaves of 0666,
// as other programs' files get. (Temporary files are created 0600.)
func SaveMode(dest string) fs.FileMode {
	if fi, err := os.Stat(dest); err == nil && fi.Mode().IsRegular() {
		return fi.Mode().Perm()
	}
	return 0o666 &^ umask
}

// SaveTarget is where a file saved to dest is written: the file a link at
// dest points to, so that saving over a link keeps the link; dest itself
// otherwise.
func SaveTarget(dest string) string {
	fi, err := os.Lstat(dest)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return dest
	}
	if target, err := filepath.EvalSymlinks(dest); err == nil {
		return target
	}
	return dest
}
