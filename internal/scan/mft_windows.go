package scan

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows"

	"moraina/internal/fsutil"
)

// openMFT opens the volume abs is on for reading its MFT: a local NTFS
// volume (fixed or removable), opened raw, which takes administrator
// rights. Without them it fails with access denied.
func openMFT(abs string) (*mftSource, error) {
	abs = mftRoot(abs)
	volRoot := volumeRoot(abs)
	if volRoot == "" {
		return nil, errors.New("not on a local volume")
	}
	if len(abs) < len(volRoot)-1 || !strings.EqualFold(abs[:len(volRoot)-1], strings.TrimSuffix(volRoot, `\`)) {
		return nil, fmt.Errorf("%s is not below its volume root %s", abs, volRoot)
	}
	p, err := windows.UTF16PtrFromString(volRoot)
	if err != nil {
		return nil, err
	}
	switch windows.GetDriveType(p) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE:
	default:
		return nil, fmt.Errorf("%s is not a local disk", volRoot)
	}
	fsName := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumeInformation(p, nil, 0, nil, nil, nil, &fsName[0], uint32(len(fsName))); err != nil {
		return nil, err
	}
	if name := windows.UTF16ToString(fsName); name != "NTFS" {
		return nil, fmt.Errorf("%s is %s, not NTFS", volRoot, name)
	}
	// \\?\Volume{guid}\ works for drive letters and folder mount points.
	guid := make([]uint16, 64)
	if err := windows.GetVolumeNameForVolumeMountPoint(p, &guid[0], uint32(len(guid))); err != nil {
		return nil, fmt.Errorf("volume of %s: %w", volRoot, err)
	}
	device := strings.TrimSuffix(windows.UTF16ToString(guid), `\`)
	dp, err := windows.UTF16PtrFromString(device)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(dp, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: volRoot, Err: err}
	}
	f := os.NewFile(uintptr(h), device)
	var rel []string
	if rest := strings.Trim(abs[len(volRoot)-1:], `\`); rest != "" {
		rel = strings.Split(rest, `\`)
	}
	return &mftSource{r: f, close: func() { _ = f.Close() }, device: volRoot, rel: rel, flush: func() { flushVolume(dp) }}, nil
}

// mftRoot returns the folder abs as the MFT names it. A root that is a
// junction (or lies below one) is read from the volume it leads to, not
// as a link on the volume it is on, and short (8.3) names (C:\PROGRA~1)
// are made long: the MFT is searched by the long names.
func mftRoot(abs string) string { return fsutil.LongForm(localFinalPath(abs)) }

// flushVolume writes out what the volume device has in the cache only.
// Reads of the volume see what is on disk; MFT records changed in the
// cache only (files written seconds ago) would be missed. Flushing a
// volume takes a handle with write access (FlushFileBuffers fails on the
// read-only one the MFT is read through), which administrators get;
// nothing is written through it. Best effort: an error changes nothing.
func flushVolume(device *uint16) {
	h, err := windows.CreateFile(device, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return
	}
	_ = windows.FlushFileBuffers(h)
	_ = windows.CloseHandle(h)
}

// isVolumeRoot reports whether abs is the root of a local volume ("C:\" or
// a volume mounted in a folder), after resolving junctions.
func isVolumeRoot(abs string) bool {
	// Short (8.3) names (C:\PROGRA~1) are made long: the MFT is searched
	// by the long names.
	abs = fsutil.LongForm(localFinalPath(abs))
	root := volumeRoot(abs)
	return root != "" && strings.EqualFold(strings.TrimSuffix(abs, `\`), strings.TrimSuffix(root, `\`))
}
