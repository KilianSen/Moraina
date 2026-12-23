package fileops

import (
	"fmt"
	"path/filepath"
)

// CheckProtected refuses path if it is one of the protected paths, lies
// inside one, or contains one: moving it to the trash would take the
// protected item along. Paths are compared ignoring case where the file
// system usually does.
func CheckProtected(path string, protected []string) error {
	p := filepath.Clean(path)
	for _, prot := range protected {
		if prot == "" {
			continue
		}
		q := filepath.Clean(prot)
		switch {
		case within(p, q):
			return fmt.Errorf("%s is protected (Settings > File actions)", q)
		case within(q, p):
			return fmt.Errorf("it contains %s, which is protected (Settings > File actions)", q)
		}
	}
	return nil
}
