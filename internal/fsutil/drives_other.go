//go:build !windows

package fsutil

// driveAlias: only Windows has drive letters.
func driveAlias(string) string { return "" }
