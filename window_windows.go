package main

import "github.com/wailsapp/wails/v3/pkg/w32"

// supportsMica reports whether the system has the Mica backdrop: Windows 11
// 22H2 (build 22621) or later.
func supportsMica() bool { return w32.SupportsBackdropTypes() }

// setNativeDark switches the window's native parts (the Mica tint, the
// window menu) between light and dark. Call it on the main thread.
func setNativeDark(hwnd uintptr, dark bool) { w32.SetTheme(hwnd, dark) }
