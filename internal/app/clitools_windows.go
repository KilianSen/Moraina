package app

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// runAdmin is for macOS.
func runAdmin(string) error { return errors.ErrUnsupported }

// exeOnPath reports whether this executable's folder is on the user's or
// the system's PATH in the registry: what a terminal opened now gets, not
// the PATH Moraina started with.
func exeOnPath() (checked, on bool) {
	exe, err := os.Executable()
	if err != nil {
		return false, false
	}
	dir := filepath.Dir(exe)
	keys := []struct {
		root registry.Key
		path string
	}{
		{registry.CURRENT_USER, `Environment`},
		{registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
	}
	for _, k := range keys {
		key, err := registry.OpenKey(k.root, k.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := key.GetStringValue("Path")
		_ = key.Close()
		if err != nil {
			continue
		}
		if x, err := registry.ExpandString(v); err == nil {
			v = x
		}
		if pathListHas(v, dir) {
			return true, true
		}
	}
	return true, false
}
