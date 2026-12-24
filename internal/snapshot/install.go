package snapshot

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"diskvis/internal/configdir"
)

// installIDFile is the file in the config folder that held the
// installation's ID, which snapshots of earlier versions recorded
// (Meta.InstallID). It is only read now: see LegacyInstallID.
const installIDFile = "install-id"

// How long secret waits for a file another process is writing.
const (
	secretTries = 10
	secretWait  = 20 * time.Millisecond
)

// secretSleep waits between the tries (a test replaces it).
var secretSleep = time.Sleep

// LegacyInstallID returns the installation ID earlier versions stored in
// the config folder, "" if there is none. It is never created any more:
// it was written into every snapshot, so it proves nothing about a file
// (see Seal); it only tells which old autosaves this installation made.
func LegacyInstallID() string {
	path, err := configdir.File(installIDFile)
	if err != nil {
		return ""
	}
	return readSecret(path, 16)
}

// secret returns the random secret snapshots are sealed with (see
// seal.go), as hex, kept in the config folder and created there the first
// time; "" if the config folder cannot be used.
func secret() string {
	const size = sealKeySize
	path, err := configdir.File(sealKeyFile)
	if err != nil {
		return ""
	}
	if s := readSecret(path, size); s != "" {
		return s
	}
	b := make([]byte, size)
	_, _ = rand.Read(b)
	s := hex.EncodeToString(b)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return ""
	}
	// Exclusive, so that two processes starting at once agree on one.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: our own file in the config folder
	if errors.Is(err, fs.ErrExist) {
		// Another process may have just created it and not written it yet.
		for range secretTries {
			if got := readSecret(path, size); got != "" {
				return got
			}
			secretSleep(secretWait)
		}
		// Damaged: replace it, in one step, and go by what is there then
		// (another process may have replaced it too).
		tmp := path + "." + s[:16] + ".tmp"
		if os.WriteFile(tmp, []byte(s+"\n"), 0o600) != nil {
			return ""
		}
		if os.Rename(tmp, path) != nil {
			_ = os.Remove(tmp)
			return ""
		}
		return readSecret(path, size)
	}
	if err != nil {
		return ""
	}
	_, werr := f.WriteString(s + "\n")
	serr := f.Sync()
	if cerr := f.Close(); werr != nil || serr != nil || cerr != nil {
		_ = os.Remove(path)
		return ""
	}
	return s
}

// readSecret reads the secret of size bytes at path, "" if there is none
// (or it is not one: 2*size hex digits).
func readSecret(path string, size int) string {
	data, err := os.ReadFile(path) //nolint:gosec // G304: our own file in the config folder
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(data))
	if _, err := hex.DecodeString(s); err != nil || len(s) != 2*size {
		return ""
	}
	return s
}
