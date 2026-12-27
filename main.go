// Command moraina is a cross-platform disk space analyzer. The app itself
// is internal/app; this package embeds what lives at the module root (the
// built frontend and the tray icons) and holds the variables the build sets.
package main

import (
	"embed"

	"moraina/internal/app"
)

//go:embed all:frontend/dist
var frontend embed.FS

//go:embed build/tray/menubar-template.png
var trayTemplatePNG []byte

//go:embed build/tray/windows-light.ico
var trayLightICO []byte

//go:embed build/tray/windows-dark.ico
var trayDarkICO []byte

//go:embed build/trayicon.png
var trayPNG []byte

// version is set for production builds by the Taskfiles:
// -ldflags "-X main.version=1.2.3" (VERSION=1.2.3 wails3 build).
var version = "dev"

// updateRepo is the GitHub repository ("owner/name") updates come from. The
// release workflow sets it: -ldflags "-X main.updateRepo=$GITHUB_REPOSITORY"
// (UPDATE_REPO=owner/name wails3 build). Builds without it never look for
// updates, and neither do builds whose version is not a release version
// ("dev").
var updateRepo = ""

func main() {
	app.Run(app.Options{
		Assets: frontend,
		Tray: app.TrayIcons{
			MacTemplate:  trayTemplatePNG,
			WindowsLight: trayLightICO,
			WindowsDark:  trayDarkICO,
			Color:        trayPNG,
		},
		Version:    version,
		UpdateRepo: updateRepo,
	})
}
