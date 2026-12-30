package fileops

import (
	"fmt"
	"path/filepath"
)

// CheckProtected refuses path if it is one of the protected paths, lies
// inside one, or contains one: moving it to the trash would take the
// protected item along. Paths are compared ignoring case where the file
// system usually does.
//
// Both sides are compared as given and as the file system sees them
// (spellings; a protected link also protects its target), so that a link,
// an 8.3 short name in a folder or a subst drive does not get around a
// protected path.
func CheckProtected(path string, protected []string) error {
	paths := spellings(path)
	for _, prot := range protected {
		if prot == "" {
			continue
		}
		q := filepath.Clean(prot)
		for _, qq := range append(spellings(q), realTarget(q)) {
			for _, p := range paths {
				p = filepath.Clean(p)
				switch {
				case within(p, qq):
					return fmt.Errorf("%s is protected (Settings > File actions)", q)
				case within(qq, p):
					return fmt.Errorf("it contains %s, which is protected (Settings > File actions)", q)
				}
			}
		}
	}
	return nil
}
