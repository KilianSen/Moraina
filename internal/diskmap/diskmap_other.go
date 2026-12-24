//go:build !windows && !linux

package diskmap

import (
	"context"
	"fmt"
	"io"
	"runtime"
)

// reason says why there is no map on this OS.
func reason() string {
	if runtime.GOOS == "darwin" {
		return "macOS does not tell programs where a file's data is on disk (APFS is copy on write, and nearly always on an SSD, where the physical layout means little)"
	}
	return "this system does not tell programs where a file's data is on disk"
}

func volumeGeometry(string) (geometry, error) {
	return geometry{volID: volID{}}, fmt.Errorf("%w: %s", ErrUnsupported, reason())
}

func volumeBitmap(context.Context, geometry) (*bitmap, error) { return nil, errNoBitmap }

func fileExtents(string, geometry) ([]Extent, error) {
	return nil, fmt.Errorf("%w: %s", ErrUnsupported, reason())
}

func extraMeta(geometry) (File, bool) { return File{}, false }

func samePath(a, b string) bool { return a == b }

func openVolume(context.Context, geometry) (io.ReaderAt, func(), error) { return nil, nil, errNoMFT }

// volID: without fileExtents, no file is told apart by volume.
type volID struct{}
