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

// installIDFile is the file in the config folder that holds InstallID.
const installIDFile = "install-id"

// How long InstallID waits for a file another process is writing.
const (
	installIDTries = 10
	installIDWait  = 20 * time.Millisecond
)

// installIDSleep waits between the tries (a test replaces it).
var installIDSleep = time.Sleep

// InstallID returns the random ID of this DiskVis installation and user,
// stored in the config folder and created there the first time; "" if
// the config folder cannot be used. Snapshots record it (Meta.InstallID),
// so that a snapshot made here can be told from one made elsewhere even
// when the other computer has the same name.
func InstallID() string {
	path, err := configdir.File(installIDFile)
	if err != nil {
		return ""
	}
	if id := readInstallID(path); id != "" {
		return id
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return ""
	}
	// Exclusive, so that two processes starting at once agree on one ID.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: our own file in the config folder
	if errors.Is(err, fs.ErrExist) {
		// Another process may have just created it and not written it yet.
		for range installIDTries {
			if got := readInstallID(path); got != "" {
				return got
			}
			installIDSleep(installIDWait)
		}
		// Damaged: replace it, in one step, and go by what is there then
		// (another process may have replaced it too).
		tmp := path + "." + id + ".tmp"
		if os.WriteFile(tmp, []byte(id+"\n"), 0o600) != nil {
			return ""
		}
		if os.Rename(tmp, path) != nil {
			_ = os.Remove(tmp)
			return ""
		}
		return readInstallID(path)
	}
	if err != nil {
		return ""
	}
	_, werr := f.WriteString(id + "\n")
	if cerr := f.Close(); werr != nil || cerr != nil {
		_ = os.Remove(path)
		return ""
	}
	return id
}

// readInstallID reads the ID at path, "" if there is none (or it is not
// one: 32 hex digits).
func readInstallID(path string) string {
	data, err := os.ReadFile(path) //nolint:gosec // G304: our own file in the config folder
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(data))
	if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
		return ""
	}
	return id
}
