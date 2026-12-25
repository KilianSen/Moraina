package main

import (
	"errors"
	"runtime"
	"slices"

	"moraina/internal/elevate"
	"moraina/internal/settings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// StartupInfo is what the frontend needs to know once, when it loads.
type StartupInfo struct {
	// ScanPath is the folder to scan at once: the command line's, else the
	// last one scanned if the settings say to reopen it; "" for the welcome
	// screen.
	ScanPath string `json:"scanPath"`
	// OpenPath is the saved scan given on the command line to open at once.
	OpenPath string `json:"openPath,omitempty"`
	// Session lists the saved scans of the last session's tabs to reopen
	// (Snapshots.RestoreTabs), when nothing was given on the command line.
	Session []string `json:"session"`
	// Tabs lists the tabs to open when the command line gave several (an
	// elevated instance gets all the tabs of the one it replaced); then
	// ScanPath, OpenPath and Session are left empty. ActiveTab is the
	// index of the one to show.
	Tabs      []LaunchTab `json:"tabs,omitempty"`
	ActiveTab int         `json:"activeTab"`
	// Elevated: running as administrator (Windows) or root.
	Elevated bool `json:"elevated"`
	// Elevation is the help offered for folders a scan was denied: "admin"
	// (relaunch as administrator), "fullDiskAccess" (macOS setting),
	// "sudo" (a command to run as root) or "" for none.
	Elevation elevate.Kind `json:"elevation"`
	// AdminUser: on Windows, UAC only asks the user to confirm; otherwise
	// it asks for an administrator's password.
	AdminUser bool `json:"adminUser"`
	// Platform is runtime.GOOS.
	Platform string `json:"platform"`
	// ForeignUser: elevated with another account's credentials than the
	// user who launched Moraina, so moving to the trash is turned off.
	ForeignUser bool `json:"foreignUser"`
}

// Startup describes how the app was started.
func (s *DiskService) Startup() StartupInfo {
	s.addLaunched(s.launches.take())
	if len(s.startTabs) > 1 {
		return s.startupTabs()
	}
	session := []string{}
	if s.startPath == "" && s.openPath == "" && s.store().Get().Snapshots.RestoreTabs {
		session = lastSession()
		s.claimSession(session)
	}
	scanPath := ""
	if len(session) == 0 {
		scanPath = s.initialScanPath()
	}
	return StartupInfo{
		ScanPath:  scanPath,
		OpenPath:  s.openPath,
		Session:   session,
		Elevated:  elevate.IsElevated(),
		Elevation: elevate.Offered(),
		AdminUser: elevate.AdminUser(),
		Platform:  runtime.GOOS,

		ForeignUser: elevate.ForeignUser(),
	}
}

// deniedListed caps how many denied folders Denied lists.
const deniedListed = 10

// DeniedInfo describes the folders a scan could not read for lack of
// permission.
type DeniedInfo struct {
	Count int64 `json:"count"`
	// Paths lists the first few of them.
	Paths []string `json:"paths"`
	// Protected (macOS): some of them are guarded by privacy protection,
	// which Full Disk Access lifts (as far as the first few listed tell),
	// or Moraina lacks Full Disk Access and the scan reaches such folders.
	Protected bool `json:"protected"`
	// Command (Linux and other Unix) scans the folder as root in a terminal.
	Command string `json:"command,omitempty"`
}

// Denied describes the folders the given scan could not read for lack of
// permission.
func (s *DiskService) Denied(generation int) (DeniedInfo, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return DeniedInfo{}, err
	}
	info := DeniedInfo{Count: sc.Progress().Denied, Paths: sc.DeniedPaths(deniedListed)}
	info.Protected = info.Count > 0 &&
		(slices.ContainsFunc(sc.DeniedPaths(100), elevate.Protected) || elevate.NeedsFullDiskAccess(sc.Tree.RootPath))
	if info.Count > 0 {
		info.Command = elevate.Command(sc.Tree.RootPath)
	}
	return info, nil
}

// RescanElevated starts Moraina again as administrator to scan path, and
// quits this instance once the new one has started. The open tabs go
// along (see RescanElevatedTabs); path is scanned in the tab shown if it
// is empty, else in a new tab. If the user declines the UAC prompt, the
// error says so and this instance goes on. Windows only.
func (s *DiskService) RescanElevated(path string) error {
	return s.relaunchElevated(s.elevatedScanArgs(path))
}

// relaunchElevated starts Moraina again as administrator with args, and
// quits this instance once the new one has started.
func (s *DiskService) relaunchElevated(args []string) error {
	if serverMode {
		return errServerMode
	}
	if elevate.Offered() != elevate.KindAdmin {
		return errors.New("rescanning as administrator is only available on Windows")
	}
	if elevate.IsElevated() {
		return errors.New("Moraina already runs as administrator") //nolint:staticcheck // ST1005: shown to the user, starts with the product name
	}
	if s.store().Get().Elevation.Offer == settings.ElevationNever {
		return errors.New("rescanning as administrator is turned off in Settings")
	}
	if err := elevate.Relaunch(append(args, elevationHandoff()...), ownerWindow()); err != nil {
		if errors.Is(err, elevate.ErrCancelled) {
			return errors.New("elevation was cancelled")
		}
		return err
	}
	// The elevated instance uses its own WebView2 data folder (see
	// elevate.WebviewDataPath), so it does not wait for this one; quit
	// right away anyway, after this call has returned to the frontend.
	go application.Get().Quit()
	return nil
}

// OpenFullDiskAccess opens the macOS setting that lets Moraina read
// folders guarded by privacy protection.
func (s *DiskService) OpenFullDiskAccess() error {
	if serverMode {
		return errServerMode
	}
	return elevate.OpenFullDiskAccess()
}
