//go:build !windows

package patterns

import "errors"

// longPath is a no-op outside Windows, which alone has 8.3 short names.
func longPath(string) (string, error) { return "", errors.ErrUnsupported }
