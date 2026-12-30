package integrate

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// lookPath reports whether name is a program in $PATH.
func lookPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// marker is in every file Moraina writes, so that only its own files count
// as installed.
const marker = "Installed by Moraina"

// xdg integrates with Linux (and BSD) desktops through freedesktop.org
// conventions and the file managers' own extension folders.
type xdg struct {
	app    App
	config string // $XDG_CONFIG_HOME
	data   string // $XDG_DATA_HOME
	has    func(string) bool
}

func (x *xdg) autostartFile() string {
	return filepath.Join(x.config, "autostart", "moraina.desktop")
}

func (x *xdg) autostart() (Status, error) {
	return fileStatus(x.app, []string{x.autostartFile()}), nil
}

func (x *xdg) setAutostart(on bool) error {
	if !on {
		return removeFile(x.autostartFile())
	}
	return writeFile(x.autostartFile(), []byte(autostartDesktop(x.app)), 0o644)
}

// fileManager is one file manager's context menu extension.
type fileManager struct {
	// commands: the file manager is installed if one of them is.
	commands []string
	// files maps each file to write to its contents and mode.
	files []menuFile
}

type menuFile struct {
	path    string
	content string
	mode    os.FileMode
}

// fileManagers lists the context menu files of every supported file
// manager.
func (x *xdg) fileManagers() []fileManager {
	dolphin := dolphinServiceMenu(x.app)
	return []fileManager{
		{
			commands: []string{"nautilus"},
			files: []menuFile{{
				path:    filepath.Join(x.data, "nautilus", "scripts", MenuLabel),
				content: nautilusScript(x.app),
				mode:    0o755,
			}},
		},
		{
			commands: []string{"dolphin"},
			files: []menuFile{
				// KDE Frameworks 6, which wants it executable…
				{path: filepath.Join(x.data, "kio", "servicemenus", "moraina.desktop"), content: dolphin, mode: 0o755},
				// …and 5.
				{path: filepath.Join(x.data, "kservices5", "ServiceMenus", "moraina.desktop"), content: dolphin, mode: 0o644},
			},
		},
		{
			commands: []string{"nemo"},
			files: []menuFile{{
				path:    filepath.Join(x.data, "nemo", "actions", "moraina.nemo_action"),
				content: nemoAction(x.app),
				mode:    0o644,
			}},
		},
	}
}

func (x *xdg) contextMenu() (Status, error) {
	var paths []string
	for _, fm := range x.fileManagers() {
		for _, f := range fm.files {
			paths = append(paths, f.path)
		}
	}
	st := fileStatus(x.app, paths)
	st.Note = "Added for the file managers found: Nautilus (Files, under Scripts), Dolphin and Nemo. " +
		"Thunar and others can run “" + x.app.Exe + " --scan %f” as a custom action."
	return st, nil
}

func (x *xdg) setContextMenu(on bool) error {
	if !on {
		for _, fm := range x.fileManagers() {
			for _, f := range fm.files {
				if ours(f.path) {
					if err := removeFile(f.path); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	found := false
	for _, fm := range x.fileManagers() {
		installed := false
		for _, c := range fm.commands {
			installed = installed || x.has(c)
		}
		if !installed {
			continue
		}
		found = true
		for _, f := range fm.files {
			if err := writeFile(f.path, []byte(f.content), f.mode); err != nil {
				return err
			}
		}
	}
	if !found {
		return errNoFileManager
	}
	return nil
}

// errNoFileManager is returned when no supported file manager is installed.
var errNoFileManager = errors.New("none of the supported file managers (Nautilus, Dolphin, Nemo) is installed")

// ours reports whether the file at path was written by Moraina.
func ours(path string) bool {
	data, err := os.ReadFile(path) //nolint:gosec // a file Moraina may have written
	return err == nil && strings.Contains(string(data), marker)
}

// fileStatus is the status of an integration made of the files at paths:
// installed if any of them is Moraina's, current if those name app.Exe
// (as written in them: quoted for a shell or a desktop entry, escaped for
// XML; a path with ', &, " or $ is in none of them as is).
func fileStatus(app App, paths []string) Status {
	st := Status{Supported: true, Current: true, Where: []string{}}
	forms := []string{
		app.Exe, xmlEscape(app.Exe), shellQuote(app.Exe), xmlEscape(shellQuote(app.Exe)), desktopQuote(app.Exe),
	}
	names := func(data string) bool {
		return slices.ContainsFunc(forms, func(f string) bool { return strings.Contains(data, f) })
	}
	for _, p := range paths {
		data, err := os.ReadFile(p) //nolint:gosec // a file Moraina may have written
		if err != nil || !strings.Contains(string(data), marker) {
			continue
		}
		st.Installed = true
		st.Where = append(st.Where, p)
		if !names(string(data)) {
			st.Current = false
		}
	}
	if !st.Installed {
		st.Current = false
	}
	return st
}

// desktopQuote quotes an argument for the Exec key of a desktop entry:
// in double quotes, with ", `, $ and \ escaped, line breaks and tabs as
// string escapes, and % doubled.
func desktopQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	q := `"` + r.Replace(s) + `"`
	// The Exec value is itself a string value, whose \ escapes are
	// resolved first: escape the backslashes once more.
	q = strings.ReplaceAll(q, `\`, `\\`)
	// A line break or tab would end the key (or start a new one): the
	// string escapes \n, \r and \t stand for them.
	q = strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(q)
	return strings.ReplaceAll(q, "%", "%%")
}

// autostartDesktop is the XDG autostart entry.
func autostartDesktop(app App) string {
	return "[Desktop Entry]\n" +
		"# " + marker + " (Settings > Integration > Start with the system).\n" +
		"Type=Application\n" +
		"Name=" + app.Name + "\n" +
		"Comment=Watches free disk space from the tray\n" +
		"Exec=" + desktopQuote(app.Exe) + " " + TrayArg + "\n" +
		"Icon=moraina\n" +
		"Terminal=false\n" +
		"X-GNOME-Autostart-enabled=true\n"
}

// dolphinServiceMenu is a KDE service menu for folders.
func dolphinServiceMenu(app App) string {
	return "[Desktop Entry]\n" +
		"# " + marker + " (Settings > Integration > Context menu).\n" +
		"Type=Service\n" +
		"MimeType=inode/directory;\n" +
		"Actions=scanWithMoraina;\n" +
		"X-KDE-ServiceTypes=KonqPopupMenu/Plugin\n" +
		"X-KDE-Priority=TopLevel\n" +
		"\n" +
		"[Desktop Action scanWithMoraina]\n" +
		"Name=" + MenuLabel + "\n" +
		"Icon=moraina\n" +
		"Exec=" + desktopQuote(app.Exe) + " " + ScanArg + " %f\n"
}

// nemoAction is a Nemo (Cinnamon) action for one selected folder.
func nemoAction(app App) string {
	return "[Nemo Action]\n" +
		"# " + marker + " (Settings > Integration > Context menu).\n" +
		"Name=" + MenuLabel + "\n" +
		"Comment=See what takes up space in %N\n" +
		"Exec=" + desktopQuote(app.Exe) + " " + ScanArg + " %F\n" +
		"Icon-Name=moraina\n" +
		"Selection=s\n" +
		"Extensions=dir;\n"
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// nautilusScript is a script in Nautilus's Scripts menu. Nautilus runs it
// in the current folder with the selected items as arguments.
func nautilusScript(app App) string {
	return "#!/bin/sh\n" +
		"# " + marker + " (Settings > Integration > Context menu).\n" +
		"# Scans the selected folder, or the current one if nothing is selected.\n" +
		"exec " + shellQuote(app.Exe) + " " + ScanArg + " \"${1:-.}\"\n"
}
