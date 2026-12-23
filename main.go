// Command diskvis is a cross-platform disk space analyzer.
package main

import (
	"embed"
	"log"
	"os"

	"diskvis/internal/elevate"
	"diskvis/internal/scan"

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
}

func main() {
	launch := parseArgs(os.Args[1:])
	app := application.New(application.Options{
		Name:        "DiskVis",
		Description: "See what takes up space on your disks (version " + version + ")",
		Services: []application.Service{
			application.NewService(&DiskService{startPath: launch.scanPath}),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		// An elevated instance gets a WebView2 data folder of its own.
		Windows: application.WindowsOptions{WebviewUserDataPath: elevate.WebviewDataPath()},
	})

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "DiskVis",
		Width:     1400,
		Height:    860,
		MinWidth:  900,
		MinHeight: 560,
		Mac: application.MacWindow{
			Backdrop: application.MacBackdropTranslucent,
			TitleBar: application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(113, 113, 122),
		URL:              "/",
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
