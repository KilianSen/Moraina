//go:build !windows && !unix

package owner

import "errors"

func of(string) (string, error) { return "", errors.ErrUnsupported }
