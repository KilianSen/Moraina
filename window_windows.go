package main

import "github.com/wailsapp/wails/v3/pkg/w32"

// supportsMica reports whether the system has the Mica backdrop: Windows 11
// 22H2 (build 22621) or later.
func supportsMica() bool { return w32.SupportsBackdropTypes() }
