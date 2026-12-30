//go:build !windows

// Command moraina-launcher is Windows-only (main_windows.go): elsewhere
// the packages put moraina itself on the PATH.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "moraina-launcher: Windows only")
	os.Exit(1)
}
