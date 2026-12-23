package scan

import (
	"os"

	"golang.org/x/sys/windows"
)

// makeHoles makes a sparse file of size bytes, all holes.
func makeHoles(path string, size int64) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var n uint32
	if err := windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil); err != nil {
		return err
	}
	return f.Truncate(size)
}
