package integrate

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// mac integrates with macOS: a LaunchAgent starts Moraina at login, and a
// Quick Action (an Automator service) adds "Scan with Moraina" to Finder's
// context menu for folders (under Quick Actions, or Services on older
// systems).
type mac struct {
	app  App
	home string
	// refresh: home is the real home folder, whose Services macOS reads.
	refresh bool
}

func (m *mac) agentFile() string {
	return filepath.Join(m.home, "Library", "LaunchAgents", m.app.ID+".plist")
}

func (m *mac) workflow() string {
	return filepath.Join(m.home, "Library", "Services", MenuLabel+".workflow")
}

// errTranslocated refuses to register a translocated copy of Moraina.
var errTranslocated = errors.New("macOS runs Moraina from a temporary copy at a random path " +
	"(App Translocation, for apps opened where they were downloaded), which the entry could not find later: " +
	"move Moraina to the Applications folder in Finder, open it from there and try again")

// translocated reports whether exe runs from the read-only copy that
// macOS makes of a quarantined app opened from where it was downloaded
// (/private/var/folders/…/AppTranslocation/<UUID>/d/Moraina.app). The
// path changes on every launch, so nothing may point at it.
func translocated(exe string) bool { return strings.Contains(exe, "/AppTranslocation/") }

func (m *mac) autostart() (Status, error) {
	st := fileStatus(m.app, []string{m.agentFile()})
	st.Note = "Takes effect the next time you log in."
	if translocated(m.app.Exe) {
		st.Note = errTranslocated.Error() + "."
	}
	return st, nil
}

func (m *mac) setAutostart(on bool) error {
	if !on {
		return removeFile(m.agentFile())
	}
	if translocated(m.app.Exe) {
		return errTranslocated
	}
	return writeFile(m.agentFile(), []byte(launchAgentPlist(m.app)), 0o644)
}

func (m *mac) contextMenu() (Status, error) {
	st := fileStatus(m.app, []string{filepath.Join(m.workflow(), "Contents", "document.wflow")})
	if st.Installed {
		st.Where = []string{m.workflow()}
	}
	st.Note = "Finder lists it under Quick Actions (or Services) when a folder is selected. " +
		"It can be turned off in System Settings > Keyboard > Keyboard Shortcuts > Services."
	if translocated(m.app.Exe) {
		st.Note = errTranslocated.Error() + "."
	}
	return st, nil
}

func (m *mac) setContextMenu(on bool) error {
	if !on {
		if !ours(filepath.Join(m.workflow(), "Contents", "document.wflow")) {
			return nil
		}
		err := removeFile(m.workflow())
		m.refreshServices()
		return err
	}
	if translocated(m.app.Exe) {
		return errTranslocated
	}
	contents := filepath.Join(m.workflow(), "Contents")
	if err := writeFile(filepath.Join(contents, "Info.plist"), []byte(workflowInfoPlist()), 0o644); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(contents, "document.wflow"), []byte(workflowDocument(m.app)), 0o644); err != nil {
		return err
	}
	m.refreshServices()
	return nil
}

// refreshServices asks macOS to read the Services folder again, so that
// the Quick Action shows (or goes) at once. Only on a Mac, and only for the
// real home folder.
func (m *mac) refreshServices() {
	if runtime.GOOS != "darwin" || !m.refresh {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "/System/Library/CoreServices/pbs", "-update").Run()
}

// xmlEscape escapes s for XML text.
func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}

const plistHeader = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
`

// launchAgentPlist starts Moraina minimised to the tray when the user logs in.
func launchAgentPlist(app App) string {
	return plistHeader +
		"<!-- " + marker + " (Settings > Integration > Start with the system). -->\n" +
		`<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + xmlEscape(app.ID) + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(app.Exe) + `</string>
		<string>` + TrayArg + `</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`
}

// workflowInfoPlist declares the Quick Action as a Finder service for
// folders.
func workflowInfoPlist() string {
	return plistHeader + `<plist version="1.0">
<dict>
	<key>NSServices</key>
	<array>
		<dict>
			<key>NSBackgroundColorName</key>
			<string>background</string>
			<key>NSIconName</key>
			<string>NSActionTemplate</string>
			<key>NSMenuItem</key>
			<dict>
				<key>default</key>
				<string>` + MenuLabel + `</string>
			</dict>
			<key>NSMessage</key>
			<string>runWorkflowAsService</string>
			<key>NSRequiredContext</key>
			<dict>
				<key>NSApplicationIdentifier</key>
				<string>com.apple.finder</string>
			</dict>
			<key>NSSendFileTypes</key>
			<array>
				<string>public.folder</string>
			</array>
		</dict>
	</array>
</dict>
</plist>
`
}

// workflowScript is the shell script the Quick Action runs with the
// selected folders as arguments: Moraina scans the first. A running Moraina
// takes the folder over (single instance); the script does not wait.
func workflowScript(app App) string {
	return "# " + marker + " (Settings > Integration > Context menu).\n" +
		"for f in \"$@\"; do\n" +
		"\t" + shellQuote(app.Exe) + " " + ScanArg + " \"$f\" >/dev/null 2>&1 &\n" +
		"\tbreak\n" +
		"done\n"
}

// workflowDocument is the Automator workflow: one "Run Shell Script"
// action that receives folders in Finder, passed as arguments.
func workflowDocument(app App) string {
	return plistHeader + `<plist version="1.0">
<dict>
	<key>AMApplicationBuild</key>
	<string>523</string>
	<key>AMApplicationVersion</key>
	<string>2.10</string>
	<key>AMDocumentVersion</key>
	<string>2</string>
	<key>actions</key>
	<array>
		<dict>
			<key>action</key>
			<dict>
				<key>AMAccepts</key>
				<dict>
					<key>Container</key>
					<string>List</string>
					<key>Optional</key>
					<true/>
					<key>Types</key>
					<array>
						<string>com.apple.cocoa.string</string>
					</array>
				</dict>
				<key>AMActionVersion</key>
				<string>2.0.3</string>
				<key>AMApplication</key>
				<array>
					<string>Automator</string>
				</array>
				<key>AMParameterProperties</key>
				<dict>
					<key>COMMAND_STRING</key>
					<dict/>
					<key>CheckedForUserDefaultShell</key>
					<dict/>
					<key>inputMethod</key>
					<dict/>
					<key>shell</key>
					<dict/>
					<key>source</key>
					<dict/>
				</dict>
				<key>AMProvides</key>
				<dict>
					<key>Container</key>
					<string>List</string>
					<key>Types</key>
					<array>
						<string>com.apple.cocoa.string</string>
					</array>
				</dict>
				<key>ActionBundlePath</key>
				<string>/System/Library/Automator/Run Shell Script.action</string>
				<key>ActionName</key>
				<string>Run Shell Script</string>
				<key>ActionParameters</key>
				<dict>
					<key>COMMAND_STRING</key>
					<string>` + xmlEscape(workflowScript(app)) + `</string>
					<key>CheckedForUserDefaultShell</key>
					<true/>
					<key>inputMethod</key>
					<integer>1</integer>
					<key>shell</key>
					<string>/bin/sh</string>
					<key>source</key>
					<string></string>
				</dict>
				<key>BundleIdentifier</key>
				<string>com.apple.RunShellScript</string>
				<key>CFBundleVersion</key>
				<string>2.0.3</string>
				<key>CanShowSelectedItemsWhenRun</key>
				<false/>
				<key>CanShowWhenRun</key>
				<true/>
				<key>Category</key>
				<array>
					<string>AMCategoryUtilities</string>
				</array>
				<key>Class Name</key>
				<string>RunShellScriptAction</string>
				<key>InputUUID</key>
				<string>6C1C9B9E-3A47-4E43-9B6F-1F0C4E3D2A01</string>
				<key>Keywords</key>
				<array>
					<string>Shell</string>
					<string>Script</string>
				</array>
				<key>OutputUUID</key>
				<string>6C1C9B9E-3A47-4E43-9B6F-1F0C4E3D2A02</string>
				<key>UUID</key>
				<string>6C1C9B9E-3A47-4E43-9B6F-1F0C4E3D2A03</string>
				<key>UnlocalizedApplications</key>
				<array>
					<string>Automator</string>
				</array>
				<key>isViewVisible</key>
				<integer>1</integer>
				<key>location</key>
				<string>309.000000:253.000000</string>
			</dict>
			<key>isViewVisible</key>
			<integer>1</integer>
		</dict>
	</array>
	<key>connectors</key>
	<dict/>
	<key>workflowMetaData</key>
	<dict>
		<key>applicationBundleIDsByPath</key>
		<dict/>
		<key>applicationPaths</key>
		<array/>
		<key>inputTypeIdentifier</key>
		<string>com.apple.Automator.fileSystemObject.folder</string>
		<key>outputTypeIdentifier</key>
		<string>com.apple.Automator.nothing</string>
		<key>presentationMode</key>
		<integer>15</integer>
		<key>processesInput</key>
		<false/>
		<key>serviceApplicationBundleID</key>
		<string>com.apple.finder</string>
		<key>serviceApplicationPath</key>
		<string>/System/Library/CoreServices/Finder.app</string>
		<key>serviceInputTypeIdentifier</key>
		<string>com.apple.Automator.fileSystemObject.folder</string>
		<key>serviceOutputTypeIdentifier</key>
		<string>com.apple.Automator.nothing</string>
		<key>serviceProcessesInput</key>
		<false/>
		<key>systemImageName</key>
		<string>NSActionTemplate</string>
		<key>useAutomaticInputType</key>
		<false/>
		<key>workflowTypeIdentifier</key>
		<string>com.apple.Automator.servicesMenu</string>
	</dict>
</dict>
</plist>
`
}
