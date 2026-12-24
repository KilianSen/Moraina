package appenv

import (
	"slices"
	"testing"
)

func TestCleanOutsideAppImage(t *testing.T) {
	env := []string{"PATH=/usr/bin", "GDK_BACKEND=x11", "APPDIR=/tmp/x", "odd"}
	if got := Clean(env); !slices.Equal(got, env) {
		t.Errorf("Clean outside an AppImage = %q", got)
	}
}

func TestCleanAppImage(t *testing.T) {
	const d = "/tmp/.mount_DiskViAbC"
	env := []string{
		"APPIMAGE=/home/u/Moraina.AppImage",
		"APPDIR=" + d,
		"ARGV0=./Moraina.AppImage",
		"OWD=/home/u",
		"HOME=/home/u",
		"PATH=" + d + "/usr/bin:/usr/local/bin:/usr/bin",
		"LD_LIBRARY_PATH=" + d + "/usr/lib:" + d + "/usr/lib/x86_64-linux-gnu",
		"XDG_DATA_DIRS=" + d + "/usr/share:/usr/share:/usr/local/share:/usr/share",
		"GSETTINGS_SCHEMA_DIR=" + d + "/usr/share/glib-2.0/schemas",
		"WEBKIT_INJECTED_BUNDLE_PATH=" + d + "/usr/lib/webkitgtk-6.0/injected-bundle/",
		"GTK_DATA_PREFIX=" + d,
		"GTK_PATH=" + d + "/usr/lib/gtk-4.0",
		"GDK_PIXBUF_MODULE_FILE=" + d + "/usr/lib/gdk-pixbuf-2.0/2.10.0/loaders.cache",
		"GDK_BACKEND=x11",
		"GTK_THEME=Adwaita:dark",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"APPIMAGE_GTK_THEME=Yaru",
		"WAYLAND_DISPLAY=wayland-0",
		"=C:=C:\\odd",
		"noequals",
	}
	want := []string{
		"HOME=/home/u",
		"PATH=/usr/local/bin:/usr/bin",
		"XDG_DATA_DIRS=/usr/share:/usr/local/share:/usr/share",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"APPIMAGE_GTK_THEME=Yaru",
		"WAYLAND_DISPLAY=wayland-0",
		"=C:=C:\\odd",
		"noequals",
	}
	if got := Clean(env); !slices.Equal(got, want) {
		t.Errorf("Clean =\n%q\nwant\n%q", got, want)
	}
}

// Without the GTK hook (Wails' launcher alone) GDK_BACKEND and GTK_THEME
// are the user's.
func TestCleanKeepsUserGTKSettings(t *testing.T) {
	env := []string{"APPIMAGE=/a.AppImage", "APPDIR=/tmp/m/", "GDK_BACKEND=x11", "GTK_THEME=Adwaita:dark"}
	want := []string{"GDK_BACKEND=x11", "GTK_THEME=Adwaita:dark"}
	if got := Clean(env); !slices.Equal(got, want) {
		t.Errorf("Clean = %q, want %q", got, want)
	}
}

// Originals an AppRun saved come back.
func TestCleanRestoresOriginals(t *testing.T) {
	const d = "/tmp/m"
	env := []string{
		"APPIMAGE=/a.AppImage", "APPDIR=" + d,
		"LD_LIBRARY_PATH=" + d + "/usr/lib:/opt/lib",
		"APPIMAGE_ORIGINAL_LD_LIBRARY_PATH=/opt/lib",
		"GDK_BACKEND=x11",
		"APPIMAGE_ORIGINAL_GDK_BACKEND=",
		"APPIMAGE_ORIGINAL_PYTHONHOME=/usr",
	}
	want := []string{"LD_LIBRARY_PATH=/opt/lib", "PYTHONHOME=/usr"}
	if got := Clean(env); !slices.Equal(got, want) {
		t.Errorf("Clean = %q, want %q", got, want)
	}
}
