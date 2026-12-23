// Command fakeapp stands in for the installed DiskVis in tests: it writes
// its arguments, one per line, to launched.txt beside itself.
package main

import (
	"os"
	"path/filepath"
	"strings"
)

func main() {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	_ = os.WriteFile(filepath.Join(filepath.Dir(exe), "launched.txt"), []byte(strings.Join(os.Args[1:], "\n")), 0o600)
}
