//go:build windows

// Command fakeinstaller stands in for the NSIS installer in tests: it
// records that it ran silently (/S) into the folder after /D=.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

func main() {
	p := syscall.GetCommandLine()
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), n*2)) != 0 {
		n++
	}
	line := syscall.UTF16ToString(unsafe.Slice(p, n))
	_, dir, ok := strings.Cut(line, " /D=")
	if !ok || !strings.Contains(line, " /S") {
		os.Exit(3)
	}
	if err := os.WriteFile(filepath.Join(dir, "installed.txt"), []byte("silent"), 0o600); err != nil {
		os.Exit(4)
	}
}
