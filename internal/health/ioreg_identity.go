package health

// On macOS a drive's identity is read from the IORegistry, which holds what
// the drive reported when it was attached: nothing reaches the drive, so a
// sleeping disk gives the same identity as an awake one (see osIdentity).
// Each block storage device (IOBlockStorageDevice: the NVMe namespace, the
// AHCI disk, the SCSI peripheral of a USB enclosure) carries its "Device
// Characteristics" (vendor, product, serial); below it lie its
// IOBlockStorageDriver, its whole-disk IOMedia (disk0), the partitions and
// the media synthesized on them (an APFS container's disk3 below disk0s2).
// So one listing, `ioreg -r -c IOBlockStorageDevice -d 7 -l -w0 -a`, maps
// every BSD disk down to an APFS container to its drive. -d 7 reaches the
// container (device, driver, whole disk, partition scheme, partition,
// container scheme, container) and leaves out its many volumes. A drive in
// a USB enclosure whose SCSI peripheral reports no serial number gets the
// USB device's (`ioreg -r -c IOUSBHostDevice -l -w0 -a`), as on Linux. Kept
// free of build constraints so that its tests run everywhere.

// ioregBlockArgs and ioregUSBArgs are the ioreg arguments of the two
// listings.
var (
	ioregBlockArgs = []string{"-r", "-c", "IOBlockStorageDevice", "-d", "7", "-l", "-w0", "-a"}
	ioregUSBArgs   = []string{"-r", "-c", "IOUSBHostDevice", "-l", "-w0", "-a"}
)

// ioregDisk is the drive a BSD disk lies on, as the IORegistry knows it.
type ioregDisk struct {
	// model is the vendor and product name, as diskutil's MediaName.
	model  string
	serial string
	// wholeDisk is the BSD name of the drive's own whole-disk medium
	// (disk0 for an APFS container disk3 on disk0s2): the one with I/O
	// counters (see macDiskAwake).
	wholeDisk string
}

// macDiskIdentity finds the drive the disk at path lies on, listing the
// IORegistry with ioreg (given its arguments). ok is false when it is not
// found, or lies on several drives (a Fusion drive).
func macDiskIdentity(path string, ioreg func(args []string) ([]byte, error)) (d ioregDisk, ok bool) {
	name := macBSDName(path)
	out, err := ioreg(ioregBlockArgs)
	if err != nil {
		return ioregDisk{}, false
	}
	disks, err := parseIoregDisks(out)
	if err != nil {
		return ioregDisk{}, false
	}
	d, ok = disks[name]
	if !ok || d.serial != "" {
		return d, ok
	}
	if out, err := ioreg(ioregUSBArgs); err == nil {
		if serials, err := parseIoregUSBSerials(out); err == nil {
			d.serial = serials[name]
		}
	}
	return d, true
}

// parseIoregDisks reads the block storage listing (see ioregBlockArgs)
// into the drive of each BSD disk below a device. A disk found below two
// devices is left out.
func parseIoregDisks(b []byte) (map[string]ioregDisk, error) {
	devices, err := ioregEntries(b)
	if err != nil {
		return nil, err
	}
	out := map[string]ioregDisk{}
	twice := map[string]bool{}
	for _, dev := range devices {
		chars, _ := dev["Device Characteristics"].(map[string]any)
		str := func(key string) string {
			s, _ := chars[key].(string)
			return cleanString(s)
		}
		d := ioregDisk{
			model:  cleanString(str("Vendor Name") + " " + str("Product Name")),
			serial: str("Serial Number"),
		}
		names := ioregBSDNames(dev, 0, nil)
		if len(names) == 0 {
			continue
		}
		// The whole disk is the shallowest medium: the driver's child.
		top := names[0]
		for _, n := range names[1:] {
			if n.depth < top.depth {
				top = n
			}
		}
		d.wholeDisk = top.name
		for _, n := range names {
			if _, dup := out[n.name]; dup {
				twice[n.name] = true
			}
			out[n.name] = d
		}
	}
	for n := range twice {
		delete(out, n)
	}
	return out, nil
}

// parseIoregUSBSerials reads the USB device listing (see ioregUSBArgs)
// into the serial number of the USB device each BSD disk lies on: the
// nearest one above it, as a hub is listed with the devices behind it.
func parseIoregUSBSerials(b []byte) (map[string]string, error) {
	devices, err := ioregEntries(b)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var walk func(e map[string]any, serial string, depth int)
	walk = func(e map[string]any, serial string, depth int) {
		if depth > maxPlistDepth {
			return
		}
		if e["IOObjectClass"] == "IOUSBHostDevice" {
			s, _ := e["USB Serial Number"].(string)
			if s == "" {
				s, _ = e["kUSBSerialNumberString"].(string)
			}
			serial = cleanString(s)
		}
		if name, ok := e["BSD Name"].(string); ok && name != "" {
			out[name] = serial
		}
		children, _ := e["IORegistryEntryChildren"].([]any)
		for _, c := range children {
			if ce, ok := c.(map[string]any); ok {
				walk(ce, serial, depth+1)
			}
		}
	}
	for _, dev := range devices {
		walk(dev, "", 0)
	}
	return out, nil
}

// ioregEntries decodes an ioreg -a listing: an array of entries, or one
// entry printed as a dictionary.
func ioregEntries(b []byte) ([]map[string]any, error) {
	v, err := decodePlist(b)
	if err != nil {
		return nil, err
	}
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	out := make([]map[string]any, 0, len(list))
	for _, e := range list {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// bsdAt is a BSD name found at a depth below a device.
type bsdAt struct {
	name  string
	depth int
}

// ioregBSDNames appends the BSD names of e's descendants to names, in
// order, with their depth.
func ioregBSDNames(e map[string]any, depth int, names []bsdAt) []bsdAt {
	if depth > maxPlistDepth {
		return names
	}
	children, _ := e["IORegistryEntryChildren"].([]any)
	for _, c := range children {
		ce, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if name, ok := ce["BSD Name"].(string); ok && name != "" {
			names = append(names, bsdAt{name, depth + 1})
		}
		names = ioregBSDNames(ce, depth+1, names)
	}
	return names
}

// macCountersDevice is the device whose I/O counters tell whether dev is
// in use: the drive's whole disk for a disk synthesized on it (an APFS
// container), which has no counters of its own.
func macCountersDevice(dev Device, d ioregDisk) Device {
	if d.wholeDisk != "" {
		dev.Path = d.wholeDisk
	}
	return dev
}

// applyMacIdentity takes the drive's identity from the IORegistry (see
// macDiskIdentity) as the one the OS reports.
func applyMacIdentity(h *Health, d ioregDisk) {
	if d.model == "" && d.serial == "" {
		return
	}
	h.Model, h.Serial = d.model, d.serial
	h.osIdentity()
}
