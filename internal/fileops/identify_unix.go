//go:build !windows

package fileops

import (
	"io/fs"
	"os"
)

// identify describes what is at path the way the scanner's lister does.
func identify(path string) (Expect, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return Expect{}, err
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return Expect{Kind: KindLink}, nil
	case fi.IsDir():
		return Expect{Kind: KindDir}, nil
	}
	return Expect{Kind: KindFile, Size: fi.Size(), MTime: fi.ModTime().Unix()}, nil
}

// identifyFile is identify: lstat already asks the file itself.
func identifyFile(path string) (Expect, error) { return identify(path) }
