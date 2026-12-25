// Command moraina is a cross-platform disk space analyzer.
package main

import (
	"embed"
	"log"
	"os"
	"runtime"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/elevate"
	"moraina/internal/logfile"
	"moraina/internal/scan"
	"moraina/internal/settings"
	"moraina/internal/update"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

// version is set for production builds by the Taskfiles:
// -ldflags "-X main.version=1.2.3" (VERSION=1.2.3 wails3 build).
var version = "dev"

func init() {
	// Registering the event lets the binding generator emit a typed API for it.
	application.RegisterEvent[scan.Progress](EventProgress)
	application.RegisterEvent[settings.Settings](EventSettings)
}

// updateWait bounds how long a Moraina restarted to update waits for the
// old one to quit.
const updateWait = time.Minute

func main() {
	// A Windows GUI program has no console: log to the config folder.
	if dir, err := configdir.Dir(); err == nil {
		logfile.Start(dir)
	}
	// Installing an update on Windows: Moraina runs as the installer
	// helper, from a copy outside the install folder (internal/update).
	if len(os.Args) > 1 && os.Args[1] == update.HelperFlag {
		os.Exit(update.RunHelper(os.Args[2:]))
	}
	launch := parseArgs(os.Args[1:])
	if launch.waitPID > 0 {
		// Restarted after an update: the old instance still holds the
		// single instance lock until it has quit.
		update.WaitForExit(launch.waitPID, updateWait)
	}
	// Moraina runs as administrator for this user: it shows what this
	// launch asked for (handover_windows.go).
	if !serverMode && handOverToElevated() {
		return
	}
	prefs := openSettings()
	// The tray icon, disk history, alerts and second launches: integration.go.
	integration := newIntegrationService(prefs, launch)
	// What a second launch or Finder asks to show before the window has
	// loaded: launches.go.
	integration.launches = &launchQueue{}
	// Drive health and its history: health.go.
	healthSvc := newHealthService(prefs, &integration.notify)
	disk := &DiskService{
		startPath: launch.scanPath, openPath: launch.openPath,
		startTabs: launch.tabs, activeTab: launch.active, prefs: prefs,
		launches: integration.launches,
	}
	// Updates from GitHub releases: update_service.go.
	updates := newUpdateService(prefs, disk, integration, updateConfig(updateRepo, version))
	app := application.New(application.Options{
		Name:        "Moraina",
		Description: "See what takes up space on your disks (version " + version + ")",
		Services: []application.Service{
			application.NewService(disk),
			application.NewService(integration),
			application.NewService(updates),
			application.NewService(healthSvc),
		},
		// A second launch hands its folder to this instance.
		SingleInstance: integration.singleInstance(),
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		// An elevated instance gets a WebView2 data folder of its own.
		Windows: application.WindowsOptions{WebviewUserDataPath: elevate.WebviewDataPath()},
		// The window class and Wayland app_id: they match moraina.desktop
		// (and its StartupWMClass) even when the binary is renamed, e.g. an
		// AppImage file, so the window shares the launcher's dock icon.
		Linux: application.LinuxOptions{ProgramName: "moraina"},
	})

	// macOS hands a saved scan opened in Finder over as an event, at start
	// as while running (launches.go). Elsewhere it comes on the command
	// line, which parseArgs and the single instance hand-over read.
	if runtime.GOOS == "darwin" {
		app.Event.OnApplicationEvent(events.Common.ApplicationOpenedWithFile, integration.onOpenedWithFile)
	}

	// The window options and the remembered size and position: window.go.
	hidden, minimised := integration.windowStart()
	openMainWindow(app, prefs.Get().Display.Theme, windowStart{
		Hidden: hidden, Minimised: minimised, Created: integration.attachWindow,
	})

	err := app.Run()
	// An elevated instance's private config folder: trust.go.
	removePrivateConfig()
	if err != nil {
		log.Fatal(err)
	}
}
