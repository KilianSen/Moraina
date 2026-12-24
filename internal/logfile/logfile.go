// Package logfile keeps the log where a program has nowhere else to write
// it: a Windows GUI program has no console, so its log went nowhere.
package logfile

import (
	"log"
	"os"
	"path/filepath"
)

// Name is the log file in the config folder; Name+".1" is the one before.
const Name = "diskvis.log"

// maxSize is the size from which the log starts afresh (the old one is
// kept as Name+".1").
const maxSize = 1 << 20

// Start sends the standard logger to dir/Name when stderr goes nowhere (a
// Windows GUI program started from Explorer). It does nothing when stderr
// is usable, and nothing as administrator: dir is in the user's profile,
// where their programs could plant a link for an elevated process to
// write through. The file stays open until the process exits.
func Start(dir string) {
	if !stderrMissing() || elevated() {
		return
	}
	if w, err := open(dir); err == nil {
		log.SetOutput(w)
	}
}

// open opens dir/Name for appending, first moving a file over maxSize to
// Name+".1".
func open(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, Name)
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() && fi.Size() >= maxSize {
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) //nolint:gosec // the config folder
}
