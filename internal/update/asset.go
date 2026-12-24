package update

import "strings"

// Kind is how this copy of Moraina was installed, which decides how it is
// updated.
type Kind string

// The install kinds.
const (
	// KindInstaller: installed on Windows with the NSIS installer; the new
	// installer runs silently once Moraina has quit.
	KindInstaller Kind = "installer"
	// KindPortable: the portable Windows exe; the new exe replaces it.
	KindPortable Kind = "portable"
	// KindMacApp: a macOS .app bundle; the new bundle replaces it.
	KindMacApp Kind = "macApp"
	// KindAppImage: a Linux AppImage; the new AppImage replaces it.
	KindAppImage Kind = "appImage"
	// KindPackage: a deb, rpm or Arch package, or anything else Moraina
	// does not replace itself: the user is only told about new releases.
	KindPackage Kind = "package"
)

// Target is what an update must fit.
type Target struct {
	OS, Arch string
	Kind     Kind
}

// Installs reports whether Moraina can install updates of this kind
// itself (the others only notify).
func (k Kind) Installs() bool {
	switch k {
	case KindInstaller, KindPortable, KindMacApp, KindAppImage:
		return true
	case KindPackage:
		return false
	default:
		return false
	}
}

// assetSuffix returns the end of the release file's name for t (after
// "moraina-<version>-"), as the release workflow names them, "" for none.
func assetSuffix(t Target) string {
	switch {
	case t.OS == "windows" && t.Arch == "amd64" && t.Kind == KindInstaller:
		return "windows-amd64-setup.exe"
	case t.OS == "windows" && t.Arch == "amd64" && t.Kind == KindPortable:
		return "windows-amd64-portable.exe"
	case t.OS == "darwin" && t.Kind == KindMacApp:
		return "macos-universal.zip" // runs on amd64 and arm64
	case t.OS == "linux" && t.Arch == "amd64" && t.Kind == KindAppImage:
		return "linux-x86_64.AppImage"
	}
	return ""
}

// SelectAsset returns the file of r that updates t, false if there is
// none (another architecture, or an install kind that only notifies).
func SelectAsset(r *Release, t Target) (Asset, bool) {
	suffix := assetSuffix(t)
	if suffix == "" {
		return Asset{}, false
	}
	v, err := r.Version()
	if err != nil {
		return Asset{}, false
	}
	name := "moraina-" + v.String() + "-" + suffix
	for _, a := range r.Assets {
		if strings.EqualFold(a.Name, name) {
			return a, true
		}
	}
	return Asset{}, false
}
