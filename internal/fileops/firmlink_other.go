//go:build !darwin

package fileops

// firmlinkAlias is for macOS.
func firmlinkAlias(string) string { return "" }
