//go:build !windows

package fileops

import "path/filepath"

// realPath returns path with its folder resolved through symbolic links
// (on macOS /var is /private/var). The item itself is not followed: a link
// is acted on as the link. It returns the cleaned path if that fails.
func realPath(path string) string {
	clean := filepath.Clean(path)
	dir, base := filepath.Dir(clean), filepath.Base(clean)
	if dir == clean {
		return clean
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return filepath.Join(dir, base)
}

// realTarget returns path resolved through symbolic links, the item
// itself followed too (for protected paths: protecting a link protects
// what it points to); realPath if that fails.
func realTarget(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return realPath(path)
}

// longForm returns path cleaned: only Windows has short (8.3) names.
func longForm(path string) string { return filepath.Clean(path) }
