//go:build !windows

package fsutil

import "path/filepath"

// LongForm returns path cleaned: only Windows has short (8.3) names.
func LongForm(path string) string { return filepath.Clean(path) }
