// Package appenv gives the programs Moraina starts the environment of the
// user's session rather than the one Moraina runs in.
//
// An AppImage's AppRun (Wails' launcher, and linuxdeploy's GTK hook when
// it runs) points many variables into the AppImage's own mount ($APPDIR):
// PATH, LD_LIBRARY_PATH, XDG_DATA_DIRS, GSETTINGS_SCHEMA_DIR,
// WEBKIT_INJECTED_BUNDLE_PATH, GTK_PATH, GTK_EXE_PREFIX, GTK_DATA_PREFIX,
// GTK_IM_MODULE_FILE, GDK_PIXBUF_MODULE_FILE, GI_TYPELIB_PATH, and forces
// GDK_BACKEND=x11 and an Adwaita GTK_THEME. A program Moraina starts (the
// image viewer xdg-open picks, the new AppImage after an update) would load
// Moraina's bundled GTK modules and libraries, run on X11, and lose them
// when Moraina quits and the mount goes away.
package appenv

import (
	"os"
	"strings"
)

// originalPrefix names variables an AppRun may set to the value a variable
// had before it changed it: APPIMAGE_ORIGINAL_<NAME>. Restored values win.
const originalPrefix = "APPIMAGE_ORIGINAL_"

// ForChild returns the environment for a program Moraina starts: the
// current one (os.Environ), cleaned by Clean.
func ForChild() []string { return Clean(os.Environ()) }

// Clean returns env ("NAME=value" entries) without what an AppImage added.
// Outside an AppImage ($APPIMAGE and an absolute $APPDIR unset) it returns
// env unchanged. Inside one:
//   - a saved original (APPIMAGE_ORIGINAL_<NAME>) is restored, or the
//     variable removed if it was empty;
//   - entries of a list (PATH and the like, split at ':') inside $APPDIR are
//     dropped, and a variable left empty is removed; this covers variables
//     that hold one path into $APPDIR;
//   - the AppImage runtime's own variables (APPIMAGE, APPDIR, ARGV0, OWD)
//     are removed;
//   - GDK_BACKEND and GTK_THEME are removed if the GTK hook ran (it sets
//     GTK_DATA_PREFIX to $APPDIR), which sets them unconditionally.
func Clean(env []string) []string {
	vars := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			vars[k] = v
		}
	}
	appdir := strings.TrimRight(vars["APPDIR"], "/")
	if vars["APPIMAGE"] == "" || !strings.HasPrefix(appdir, "/") {
		return env
	}
	gtkHook := inside(vars["GTK_DATA_PREFIX"], appdir)

	out := make([]string, 0, len(env))
	restored := map[string]bool{}
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, kv)
			continue
		}
		if strings.HasPrefix(k, originalPrefix) {
			continue
		}
		if orig, saved := vars[originalPrefix+k]; saved {
			restored[k] = true
			if orig != "" {
				out = append(out, k+"="+orig)
			}
			continue
		}
		switch k {
		case "APPIMAGE", "APPDIR", "ARGV0", "OWD":
			continue
		case "GDK_BACKEND", "GTK_THEME":
			if gtkHook {
				continue
			}
		}
		if v, keep := withoutAppDir(v, appdir); keep {
			out = append(out, k+"="+v)
		}
	}
	// A variable the AppRun set that was not set before, with its
	// original saved as empty, was removed above; one that was set
	// before and that the AppRun removed comes back.
	for k, v := range vars {
		name, ok := strings.CutPrefix(k, originalPrefix)
		if ok && name != "" && !restored[name] && v != "" {
			out = append(out, name+"="+v)
		}
	}
	return out
}

// withoutAppDir drops the ':'-separated entries of v inside appdir. It
// reports false if v had entries and none is left.
func withoutAppDir(v, appdir string) (string, bool) {
	if !strings.Contains(v, appdir) {
		return v, true
	}
	parts := strings.Split(v, ":")
	kept := parts[:0]
	for _, p := range parts {
		if !inside(p, appdir) {
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		return "", false
	}
	return strings.Join(kept, ":"), true
}

// inside reports whether path is appdir or inside it.
func inside(path, appdir string) bool {
	return path == appdir || strings.HasPrefix(path, appdir+"/")
}
