//go:build !linux && !darwin

package scan

// pseudoMounts knows no kernel filesystems here: Windows has none in the
// tree, and other systems are not supported beyond the basics.
func pseudoMounts() map[string]bool { return nil }

// bindMounts returns nil: there are no bind mounts here.
func bindMounts() map[string]bool { return nil }
