//go:build !windows && !linux && !darwin

package volumes

// candidates falls back to the filesystem root on other systems.
func candidates() []Volume { return []Volume{{Path: "/", Label: "/"}} }

// statVolume reports no size: there is no portable statfs.
func statVolume(v Volume) (Volume, error) { return v, nil }
