// Command diskvis is a cross-platform disk space analyzer.
package main

import (
	"embed"
	"log"
	"os"

	"diskvis/internal/elevate"
	"diskvis/internal/scan"
	"diskvis/internal/settings"

	"github.com/wailsapp/wails/v3/pkg/application"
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

func main() {
	launch := parseArgs(os.Args[1:])
	prefs := openSettings()
	// The tray icon, disk history, alerts and second launches: integration.go.
	integration := newIntegrationService(prefs, launch)
	app := application.New(application.Options{
		Name:        "DiskVis",
		Description: "See what takes up space on your disks (version " + version + ")",
		Services: []application.Service{
			application.NewService(&DiskService{
				startPath: launch.scanPath, openPath: launch.openPath,
				startTabs: launch.tabs, activeTab: launch.active, prefs: prefs,
			}),
			application.NewService(integration),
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
	})

	// The window options and the remembered size and position: window.go.
	hidden, minimised := integration.windowStart()
	openMainWindow(app, prefs.Get().Display.Theme, windowStart{
		Hidden: hidden, Minimised: minimised, Created: integration.attachWindow,
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
