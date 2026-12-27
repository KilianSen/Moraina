package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"moraina/internal/configdir"
	"moraina/internal/elevate"
	"moraina/internal/fileops"
	"moraina/internal/scan"
	"moraina/internal/settings"
	"moraina/internal/snapshot"
)

// Which saved scans are trusted to name files on this computer, so that
// Reveal, Open and Move to trash may act on their paths. A scan made
// elsewhere, or a crafted file, must not be: its paths could name any file
// here.

// madeHere reports whether the snapshot with meta, read from file, was
// made by this installation on this computer and not changed since: its
// seal checked out when it was read (snapshot.Meta.Sealed; see
// internal/snapshot/seal.go). A file shared with someone and sent back
// edited does not. Unsealed files written by earlier versions (which
// recorded an installation ID that every file carried, so it proved
// nothing) are trusted only if they are autosaves that were there when
// this version first looked (legacyTrusted); saved or opened files from
// before are not, and must be rescanned to act on their files.
func madeHere(meta *snapshot.Meta, file string) bool {
	if meta.OS != runtime.GOOS {
		return false
	}
	if meta.Sealed {
		return true
	}
	return meta.Seal == "" && legacyTrusted(meta, file)
}

// looksMadeHere is madeHere for a file whose metadata alone was read (the
// lists of saved scans): a seal cannot be checked without reading all of
// the file, so one that is there counts. It only decides an icon; opening
// the file checks the seal.
func looksMadeHere(meta *snapshot.Meta, file string) bool {
	if meta.Seal != "" {
		m := *meta
		m.Sealed = true
		return madeHere(&m, file)
	}
	return madeHere(meta, file)
}

// legacyFile lists the autosaves of earlier versions, unsealed, that were
// in the autosave folder the first time this version looked: written by
// Moraina itself (a received file does not land there), and trusted as
// long as they are unchanged (same size and time).
const legacyFile = "legacy-autosaves.json"

// legacyEntry is an autosave in the legacy list.
type legacyEntry struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"` // unix nanoseconds
}

// legacyMu guards the legacy list.
var legacyMu sync.Mutex

// legacyTrusted reports whether file, unsealed, with meta, is in the
// legacy list and unchanged since.
func legacyTrusted(meta *snapshot.Meta, file string) bool {
	if file == "" || snapshot.IsUNC(meta.RootPath) {
		return false
	}
	fi, err := os.Stat(file)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(legacyList(), func(e legacyEntry) bool {
		return sameRoot(e.Path, file) && e.Size == fi.Size() && e.MTime == fi.ModTime().UnixNano()
	})
}

// legacyList returns the legacy list, making it from the autosave folder
// if there is none yet.
func legacyList() []legacyEntry {
	legacyMu.Lock()
	defer legacyMu.Unlock()
	path, err := configdir.File(legacyFile)
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // our own file in the config dir
	if err == nil {
		var list []legacyEntry
		_ = json.Unmarshal(data, &list)
		return list
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	list := oldAutosaves()
	data, _ = json.Marshal(list)
	_ = settings.WriteAtomic(path, data)
	return list
}

// oldAutosaves lists the unsealed autosaves that earlier versions trusted:
// with this installation's old ID, or from before IDs with this computer's
// name and a local root.
func oldAutosaves() []legacyEntry {
	list := []legacyEntry{}
	dir, err := autosaveDir()
	if err != nil {
		return list
	}
	entries, _ := os.ReadDir(dir)
	id := snapshot.LegacyInstallID()
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), snapshot.Ext) {
			continue
		}
		file := filepath.Join(dir, e.Name())
		m, err := snapshot.ReadMeta(file)
		if err != nil || m.Seal != "" || m.OS != runtime.GOOS || snapshot.IsUNC(m.RootPath) {
			continue
		}
		if (m.InstallID != "" && m.InstallID != id) || (m.InstallID == "" && !snapshot.IsLocal(m.Host)) {
			continue
		}
		if fi, err := e.Info(); err == nil {
			list = append(list, legacyEntry{Path: file, Size: fi.Size(), MTime: fi.ModTime().UnixNano()})
		}
	}
	return list
}

// originOf describes where a scan read from file with meta comes from.
func originOf(file string, meta *snapshot.Meta) *scan.Origin {
	return &scan.Origin{
		File: file, TakenAt: meta.TakenAt, Host: meta.Host, OS: meta.OS,
		Remote: !madeHere(meta, file), InstallID: meta.InstallID, Volume: meta.Volume,
	}
}

// checkSavedFolder makes the extra checks for moving a folder of a saved
// scan to the trash: the folder may have been replaced by another one with
// the same name since. It must still be on the volume it was on (when the
// snapshot recorded it), and most of its items must still be there under
// the same names. Live scans are kept up to date and need neither.
func checkSavedFolder(sc *scan.Scan, id uint32, path string) error {
	o := sc.Origin()
	if o == nil {
		return nil
	}
	if o.Volume != "" {
		if v, err := fileops.VolumeID(path); err != nil || v != o.Volume {
			return errors.New("it is no longer on the drive it was on when the scan was saved; rescan before moving it to the trash")
		}
	}
	recorded := sc.Tree.ChildNames(id)
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	fold := snapshot.FoldCase(runtime.GOOS)
	key := func(s string) string {
		if fold {
			return strings.ToLower(s)
		}
		return s
	}
	onDisk := make(map[string]bool, len(entries))
	for _, e := range entries {
		onDisk[key(e.Name())] = true
	}
	common := 0
	for _, n := range recorded {
		if onDisk[key(n)] {
			common++
		}
	}
	if larger := max(len(recorded), len(entries)); common*2 < larger {
		return fmt.Errorf("the folder no longer looks as it did when the scan was saved (%d of %d items match); "+
			"rescan before moving it to the trash", common, larger)
	}
	return nil
}

// The elevated instance learns from its command line which user launched
// it (--for-user), to tell whether it runs as that user. Only an elevated
// instance honours it: a normal one always is the launching user.
//
// Its config folder is in the user's profile, which programs that do not
// run as administrator may change: they could replace it with a link so
// that the administrator's process writes and deletes elsewhere, or (when
// it runs as another account) feed it settings and saved scans. So it
// never takes the folder from its command line (an older --config-dir is
// ignored) nor from an inherited $MORAINA_CONFIG_DIR (configdir drops
// it), and uses:
//   - its own user's folder (the same as the launching instance's when it
//     runs as that user), if no folder on the way is a link; it is then
//     kept open, so that none can be swapped while it runs
//     (configdir.Guard);
//   - otherwise, and always when it runs as another account (an
//     administrator's credentials typed for a standard user) or inherited
//     $MORAINA_CONFIG_DIR (which asked for another folder than the
//     user's, or was planted), a new private folder that is deleted when it quits: settings start from
//     the defaults, nothing is written into anyone's profile, and the
//     user's saved scans, opened from there, are not trusted (they are
//     not sealed with this folder's key).
//
// A server build never does this: it has its own config folder
// (useServerConfig) and does not act as administrator.
func init() {
	if !elevatedConfigApplies(elevate.IsElevated()) {
		return
	}
	user, _ := elevate.ParseHandoff(os.Args[1:])
	elevate.SetLaunchingUser(user)
	if os.Getenv(configdir.EnvOverride) != "" {
		// Only a test binary gets here with it set: an elevated process
		// drops the variable it inherited (see configdir).
		return
	}
	useElevatedConfig(elevatedPrivate(configdir.DroppedOverride(), elevate.ForeignUser))
}

// elevatedConfigApplies reports whether init chooses the config folder of
// an elevated instance: elevated, and not a server build.
func elevatedConfigApplies(elevated bool) bool {
	return elevated && !serverMode
}

// elevatedPrivate reports whether an elevated instance uses a private
// config folder rather than its user's own: when it dropped an inherited
// $MORAINA_CONFIG_DIR, or runs as another account (foreign, asked only
// then).
func elevatedPrivate(dropped bool, foreign func() bool) bool {
	return dropped || foreign()
}

// privateConfig is the private config folder of an elevated instance, ""
// if it uses its user's own.
var privateConfig string

// useElevatedConfig chooses the config folder of an elevated instance (see
// init); foreign: it runs as another account than the launching user.
func useElevatedConfig(foreign bool) {
	if !foreign {
		dir, err := configdir.Dir()
		if err == nil {
			err = configdir.Guard(dir, autosaveSubdir)
		}
		if err == nil {
			return
		}
		log.Printf("config folder not used as administrator: %v", err)
	}
	dir, err := newPrivateConfig(configdir.Guard)
	if err != nil {
		// Nowhere safe to keep anything: trust no saved scan at least.
		log.Printf("no private config folder: %v", err)
		snapshot.DisableSeal()
		return
	}
	privateConfig = dir
	_ = os.Setenv(configdir.EnvOverride, dir)
}

// newPrivateConfig makes a private config folder for an elevated instance
// and guards it, and its autosave folder, like its user's own (guard:
// configdir.Guard): it is in the user's temporary folder, where their
// programs could replace a folder with a link. If guarding fails the
// folder (which a failed Guard keeps no handle on) is deleted and must
// not be used.
func newPrivateConfig(guard func(string, ...string) error) (string, error) {
	dir, err := os.MkdirTemp("", "Moraina-admin-")
	if err != nil {
		return "", err
	}
	if err := guard(dir, autosaveSubdir); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// removePrivateConfig deletes the private config folder when Moraina quits
// (closing the guarded folders first: open, they cannot be deleted).
func removePrivateConfig() {
	if privateConfig != "" {
		configdir.Release()
		_ = os.RemoveAll(privateConfig)
	}
}

// elevationHandoff are the arguments RescanElevated passes to the elevated
// instance about this user: who it is. The config folder is not passed
// (see init).
func elevationHandoff() []string {
	return elevate.HandoffArgs("")
}
