//go:build !darwin

package scan

// macDataVolume only matters on macOS; see firmlinks_darwin.go.
func macDataVolume(uint64) (dataDev uint64, firmlinks map[string]string) { return 0, nil }
