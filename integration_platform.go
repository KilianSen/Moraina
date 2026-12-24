package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"moraina/internal/sessionbus"
)

// integrationExe returns the program the autostart and context menu
// entries start: this executable, or the AppImage it runs from. Inside an
// AppImage os.Executable is in a mount (/tmp/.mount_XXXX/usr/bin/moraina)
// that goes away when Moraina quits; the AppImage file itself stays.
func integrationExe() string {
	exe, err := os.Executable()
	if err == nil {
		if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			exe = resolved
		}
	}
	if runtime.GOOS == "linux" {
		if img := appImagePath(exe, os.Getenv); img != "" {
			return img
		}
	}
	return exe
}

// appImagePath returns the AppImage file exe runs from, or "". The AppImage
// runtime sets $APPIMAGE (the file) and $APPDIR (its mount); both are
// inherited by programs started from an AppImage, so exe must be inside
// $APPDIR for them to describe Moraina.
func appImagePath(exe string, getenv func(string) string) string {
	img, dir := getenv("APPIMAGE"), getenv("APPDIR")
	if img == "" || dir == "" || !filepath.IsAbs(img) || !filepath.IsAbs(dir) {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	rel, err := filepath.Rel(dir, exe)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return ""
	}
	if fi, err := os.Stat(img); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return filepath.Clean(img)
}

// singleInstanceUsable reports whether Wails' single instance lock can
// work. On Linux it needs the D-Bus session bus: without one Wails would
// treat the failed lock as fatal and Moraina would exit at once. Then
// Moraina runs without the lock, and a second launch opens a second
// window.
func singleInstanceUsable() bool {
	ok, err := sessionbus.Available()
	if !ok {
		log.Printf("no D-Bus session bus (%v): running without the single instance lock", err)
	}
	return ok
}

// trayUsable reports whether a tray icon would be seen. On Linux the
// icon needs a StatusNotifierItem host, which vanilla GNOME lacks: hiding
// the window into a tray that does not show would leave Moraina running
// out of reach.
func trayUsable() bool { return sessionbus.TrayHost() }

// trayUnavailableNote explains a missing tray host, for the settings.
func trayUnavailableNote() string {
	return "The desktop shows no tray icons (it runs no StatusNotifierItem host; on GNOME, " +
		"the AppIndicator extension adds one). Until it does, closing the window quits Moraina " +
		"and starting with the system opens it minimised."
}

// startToastActivator starts the notifications service at once when
// Windows started Moraina to deliver a click on a notification shown
// before it quit (-Embedding): the service registers the COM class that
// receives the click, whose action then runs (show the window, scan the
// drive). Otherwise the service starts with the first notification.
func (s *IntegrationService) startToastActivator() {
	if !s.launch.embedding {
		return
	}
	go func() {
		if _, err := s.notify.start(); err != nil {
			log.Printf("notifications: %v", err)
		}
	}()
}
