package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A staged update is the release file in Dir/<version>/, with the
// release's SHA256SUMS and SHA256SUMS.sig beside it. The state file only
// says which version is staged: it is in the user's profile, where any
// program the user runs can edit it, so the file is verified against the
// signed checksums again before it is installed (Apply, and the installer
// helper, which runs it with administrator rights if it installs for all
// users), and paths from the state file are only acted on when they are
// where the updater puts its files.

// ErrNotStaged refuses a staged file that is not where and what the
// updater stages.
var ErrNotStaged = errors.New("the staged update is not one Moraina downloaded")

// assetName returns the release file's name for version v and target t,
// "" if there is none.
func assetName(v Version, t Target) string {
	suffix := assetSuffix(t)
	if suffix == "" {
		return ""
	}
	return "moraina-" + v.String() + "-" + suffix
}

// stagedFile checks that path is <updates>/<version>/<the release file of
// that version for t> and returns its folder and name.
func stagedFile(updates, path string, t Target) (dir, name string, err error) {
	if updates == "" || !filepath.IsAbs(path) {
		return "", "", ErrNotStaged
	}
	path = filepath.Clean(path)
	dir, name = filepath.Dir(path), filepath.Base(path)
	v, err := ParseVersion(filepath.Base(dir))
	want := assetName(v, t)
	if err != nil || v.String() != filepath.Base(dir) || filepath.Dir(dir) != filepath.Clean(updates) ||
		want == "" || !strings.EqualFold(name, want) {
		return "", "", ErrNotStaged
	}
	return dir, name, nil
}

// saveSums keeps the release's checksums and their signature in dir,
// beside the staged file.
func saveSums(dir string, sums, sig []byte) error {
	if err := writeAtomic(filepath.Join(dir, SumsName), sums); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, SigName), sig)
}

// stagedChecksum returns the checksum of the file name in dir from the
// signed checksums kept beside it, verified with key.
func stagedChecksum(dir, name string, key ed25519.PublicKey) ([32]byte, error) {
	if key == nil {
		return [32]byte{}, ErrBadSignature
	}
	sums, err := readSmall(filepath.Join(dir, SumsName))
	if err != nil {
		return [32]byte{}, err
	}
	sig, err := readSmall(filepath.Join(dir, SigName))
	if err != nil {
		return [32]byte{}, err
	}
	list, err := VerifySums(sums, sig, key)
	if err != nil {
		return [32]byte{}, err
	}
	want, ok := list[name]
	if !ok {
		return [32]byte{}, ErrNoChecksum
	}
	return want, nil
}

// readSmall reads a file of at most maxSumsSize bytes.
func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // a file in the updater's own folder
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxSumsSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSumsSize {
		return nil, ErrTooLarge
	}
	return b, nil
}

// openVerified opens the file at path so that it cannot be changed,
// replaced or renamed (nor its folders) while it is open, where the OS
// allows that (Windows: no write or delete sharing), and checks that it
// has the checksum want. The caller runs it and then closes it, so that
// what runs is what was verified.
func openVerified(path string, want [32]byte) (*os.File, error) {
	f, err := openHeld(path)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		_ = f.Close()
		return nil, err
	}
	if [32]byte(h.Sum(nil)) != want {
		_ = f.Close()
		return nil, ErrBadChecksum
	}
	return f, nil
}

// leftoverOf reports whether p is something an update of the install at
// target leaves beside it: the replaced exe or AppImage
// (".<name>.old-<n>", "<name>.old" from earlier versions), the unpacking
// folder (".moraina-update-*") that holds a replaced bundle, or a replaced
// bundle beside it ("<name>.old-<n>", from earlier versions).
// Only those are removed at the next start.
func leftoverOf(target, p string) bool {
	if target == "" || !filepath.IsAbs(p) {
		return false
	}
	target, p = filepath.Clean(target), filepath.Clean(p)
	if filepath.Dir(p) != filepath.Dir(target) || p == target {
		return false
	}
	name, base := filepath.Base(p), filepath.Base(target)
	return strings.HasPrefix(name, "."+base+".old-") || name == base+".old" ||
		strings.HasPrefix(name, base+".old-") || strings.HasPrefix(name, ".moraina-update-")
}

// sweepLeftovers removes the unpacking folders (".moraina-update-*")
// beside an app bundle that an interrupted update left and the state file
// does not list: one holds a whole app, the new one or the old. Folders
// changed in the last hour are left alone, as another account's Moraina
// may be updating the same bundle.
func sweepLeftovers(in Install, now time.Time) {
	if in.Kind != KindMacApp || in.Unwritable != nil || in.Path == "" {
		return
	}
	dir := filepath.Dir(in.Path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), ".moraina-update-") {
			continue
		}
		if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > time.Hour {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// helperConfig is what the installer helper checks against.
type helperConfig struct {
	// key verifies the checksums (BuiltinKey).
	key ed25519.PublicKey
	// updates is the updater's folder: the helper runs from
	// <updates>/helper, and the installer must be a staged update in it.
	updates string
	target  Target
	// installDir reports whether a folder is where the installer
	// installed Moraina.
	installDir func(string) bool
}

// errNotInstallDir refuses a --dir that is not an install folder.
var errNotInstallDir = errors.New("not a folder Moraina was installed into")

// checkInstaller verifies the installer for the helper: a staged update
// in cfg.updates, listed in the signed checksums beside it. It returns
// the installer held open (see openVerified).
func checkInstaller(installer string, cfg helperConfig) (*os.File, error) {
	dir, name, err := stagedFile(cfg.updates, installer, cfg.target)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", installer, err)
	}
	want, err := stagedChecksum(dir, name, cfg.key)
	if err != nil {
		return nil, err
	}
	return openVerified(installer, want)
}
