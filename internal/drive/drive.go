// Package drive tells what kind of storage device a path lives on: a solid
// state drive or a spinning hard disk, how it is attached, and whether it
// takes TRIM. The disk map's advice depends on it: an SSD must never be
// defragmented, a hard disk may benefit.
//
// Each OS answers from what it already knows about the device, without
// administrator rights where it can: on Windows the storage property
// queries (seek penalty, TRIM, bus type), on Linux sysfs (queue/rotational,
// queue/discard_max_bytes), on macOS diskutil. What a USB bridge reports
// may be wrong (some claim every disk rotates), so Kind is what the OS
// reports, not a measurement.
package drive

import "errors"

// Kind is the type of storage medium.
type Kind string

const (
	// KindUnknown means the OS did not say (virtual disks, some RAID
	// controllers and USB bridges, network shares).
	KindUnknown Kind = "unknown"
	// KindSSD is flash storage: no seek penalty.
	KindSSD Kind = "ssd"
	// KindHDD is a spinning disk: reading scattered blocks costs seeks.
	KindHDD Kind = "hdd"
)

// Info describes the device a path is on.
type Info struct {
	Kind Kind `json:"kind"`
	// Bus is how the device is attached: "NVMe", "SATA", "USB", "SAS",
	// "SCSI", "SD", "Virtual", "RAID" or "" when unknown.
	Bus string `json:"bus"`
	// Model is the vendor and product name, when the OS gives it.
	Model     string `json:"model"`
	Removable bool   `json:"removable"`
	// TrimSupported tells whether the device accepts TRIM (discard); nil
	// when unknown.
	TrimSupported *bool `json:"trimSupported"`
	// TrimLayer names a device stacked between the filesystem and the
	// disk (a LUKS or LVM device mapper target, md RAID) that does not
	// pass TRIM on although the disk takes it: "dm-0 (cryptroot)". ""
	// when none blocks it or that is not known (Linux only).
	TrimLayer string `json:"trimLayer"`
	// TrimEnabled tells whether the OS sends TRIM for this filesystem: the
	// Windows DisableDeleteNotify setting. nil when not known (Linux
	// trims through fstrim or the discard mount option, which this does
	// not inspect; macOS trims Apple SSDs on its own).
	TrimEnabled *bool `json:"trimEnabled"`
	// Device names the device: \\.\PhysicalDrive0, /dev/nvme0n1, disk0.
	Device string `json:"device"`

	// The rest is for drive health only, not sent to the frontend.

	// SMARTStatus is the drive's SMART verdict as macOS reports it
	// ("Verified", "Failing", "Not Supported"), "" elsewhere.
	SMARTStatus string `json:"-"`
	// Array names the device stacked on several disks that the path is on
	// (Linux md RAID or a device mapper target spanning disks: "md0"),
	// and Members are those disks; Device is the first of them. Empty for
	// a path on a single disk.
	Array   string `json:"-"`
	Members []Info `json:"-"`
}

// ErrUnsupported is returned where the OS has no way to ask.
var ErrUnsupported = errors.New("drive information is not available on this system")

// Of returns what is known about the device the path is on. A partial
// answer comes with a nil error: fields the OS did not give stay empty or
// nil, and Kind is KindUnknown.
func Of(path string) (Info, error) {
	return query(path)
}
