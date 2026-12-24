//go:build unix

package scan

import "os"

// makeHoles makes a file of size bytes, all holes.
func makeHoles(path string, size int64) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Truncate(size)
}
