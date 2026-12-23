//go:build !windows && !linux && !darwin

package volumes

// List falls back to the filesystem root on other systems.
func List() []Volume { return []Volume{{Path: "/", Label: "/"}} }
