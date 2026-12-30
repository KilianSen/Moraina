package health

import (
	"errors"
	"slices"
	"testing"
)

// fakeIoreg answers ioreg's two listings from block and usb (an error if
// nil) and records which were asked.
func fakeIoreg(block, usb []byte, asked *[]string) func([]string) ([]byte, error) {
	return func(args []string) ([]byte, error) {
		class := args[slices.Index(args, "-c")+1]
		*asked = append(*asked, class)
		out := block
		if class == "IOUSBHostDevice" {
			out = usb
		}
		if out == nil {
			return nil, errors.New("ioreg failed")
		}
		return out, nil
	}
}

func TestParseIoregDisksAppleSSD(t *testing.T) {
	// Captured on an Apple silicon Mac (serial number and UUIDs replaced).
	disks, err := parseIoregDisks(fixture(t, "ioreg-identity-apple-ssd.plist"))
	if err != nil {
		t.Fatal(err)
	}
	want := ioregDisk{model: "APPLE SSD AP0512Z", serial: "FAKESERIAL000001", wholeDisk: "disk0"}
	// disk3 is the APFS container "/" lies on, synthesized on disk0s2.
	for _, name := range []string{"disk0", "disk0s1", "disk0s2", "disk1", "disk3"} {
		if disks[name] != want {
			t.Errorf("%s = %+v", name, disks[name])
		}
	}
	// -d 7 leaves out the volumes.
	if _, ok := disks["disk3s1"]; ok {
		t.Error("a volume was listed")
	}
}

func TestMacDiskIdentity(t *testing.T) {
	block := fixture(t, "ioreg-identity-apple-ssd.plist")
	for _, path := range []string{"disk3", "/dev/disk3", "/dev/rdisk3"} {
		var asked []string
		d, ok := macDiskIdentity(path, fakeIoreg(block, nil, &asked))
		if !ok || d.model != "APPLE SSD AP0512Z" || d.serial != "FAKESERIAL000001" || d.wholeDisk != "disk0" {
			t.Errorf("%s: %+v %v", path, d, ok)
		}
		if !slices.Equal(asked, []string{"IOBlockStorageDevice"}) {
			t.Errorf("%s: asked %v, want the block storage listing only (a serial was found)", path, asked)
		}
	}
	var asked []string
	if d, ok := macDiskIdentity("disk9", fakeIoreg(block, nil, &asked)); ok {
		t.Errorf("unknown disk: %+v", d)
	}
	if d, ok := macDiskIdentity("disk3", fakeIoreg(nil, nil, &asked)); ok {
		t.Errorf("ioreg failed: %+v", d)
	}
	if d, ok := macDiskIdentity("disk3", fakeIoreg([]byte("not a plist"), nil, &asked)); ok {
		t.Errorf("bad output: %+v", d)
	}
}

// usbBlock is a block storage listing (synthetic, in the format of
// ioregBlockArgs) of a hard disk in a USB enclosure whose SCSI peripheral
// reports no serial number: whole disk disk4, an APFS container disk5 on
// disk4s2.
const usbBlock = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><array><dict>
	<key>IOObjectClass</key><string>IOBlockStorageServices</string>
	<key>Device Characteristics</key><dict>
		<key>Vendor Name</key><string>WD      </string>
		<key>Product Name</key><string>Elements 25A2   </string>
		<key>Product Revision Level</key><string>1021</string>
	</dict>
	<key>IORegistryEntryChildren</key><array><dict>
		<key>IOObjectClass</key><string>IOBlockStorageDriver</string>
		<key>IORegistryEntryChildren</key><array><dict>
			<key>IOObjectClass</key><string>IOMedia</string>
			<key>BSD Name</key><string>disk4</string>
			<key>IORegistryEntryChildren</key><array><dict>
				<key>IOObjectClass</key><string>IOGUIDPartitionScheme</string>
				<key>IORegistryEntryChildren</key><array><dict>
					<key>IOObjectClass</key><string>IOMedia</string>
					<key>BSD Name</key><string>disk4s2</string>
					<key>IORegistryEntryChildren</key><array><dict>
						<key>IOObjectClass</key><string>AppleAPFSContainerScheme</string>
						<key>IORegistryEntryChildren</key><array><dict>
							<key>IOObjectClass</key><string>AppleAPFSMedia</string>
							<key>BSD Name</key><string>disk5</string>
						</dict></array>
					</dict></array>
				</dict></array>
			</dict></array>
		</dict></array>
	</dict></array>
</dict></array></plist>`

// usbEnclosure is the USB device of usbBlock's enclosure (synthetic, in
// the format of ioregUSBArgs, its drivers and nubs left out).
const usbEnclosure = `<dict>
	<key>IOObjectClass</key><string>IOUSBHostDevice</string>
	<key>USB Product Name</key><string>Elements 25A2</string>
	<key>USB Serial Number</key><string>575833314141</string>
	<key>IORegistryEntryChildren</key><array><dict>
		<key>IOObjectClass</key><string>IOUSBHostInterface</string>
		<key>IORegistryEntryChildren</key><array><dict>
			<key>IOObjectClass</key><string>IOMedia</string>
			<key>BSD Name</key><string>disk4</string>
			<key>IORegistryEntryChildren</key><array><dict>
				<key>IOObjectClass</key><string>AppleAPFSMedia</string>
				<key>BSD Name</key><string>disk5</string>
			</dict></array>
		</dict></array>
	</dict></array>
</dict>`

// usbHosts is a USB device listing: a hub with a serial number, the
// enclosure behind it, which ioreg lists again on its own.
const usbHosts = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><array>
<dict>
	<key>IOObjectClass</key><string>IOUSBHostDevice</string>
	<key>USB Product Name</key><string>USB3.0 Hub</string>
	<key>USB Serial Number</key><string>HUBSERIAL</string>
	<key>IORegistryEntryChildren</key><array>` + usbEnclosure + `</array>
</dict>
` + usbEnclosure + `
</array></plist>`

func TestMacDiskIdentityUSB(t *testing.T) {
	for _, path := range []string{"disk4", "disk5"} {
		var asked []string
		d, ok := macDiskIdentity(path, fakeIoreg([]byte(usbBlock), []byte(usbHosts), &asked))
		if !ok || d.model != "WD Elements 25A2" || d.serial != "575833314141" || d.wholeDisk != "disk4" {
			t.Errorf("%s: %+v %v", path, d, ok)
		}
		if !slices.Equal(asked, []string{"IOBlockStorageDevice", "IOUSBHostDevice"}) {
			t.Errorf("%s: asked %v", path, asked)
		}
	}
	// No USB listing (ioreg prints nothing when nothing matches): the
	// drive is still known, without a serial number.
	var asked []string
	d, ok := macDiskIdentity("disk5", fakeIoreg([]byte(usbBlock), []byte{}, &asked))
	if !ok || d.model != "WD Elements 25A2" || d.serial != "" {
		t.Errorf("no USB listing: %+v %v", d, ok)
	}
}

func TestParseIoregDisksOnTwoDrives(t *testing.T) {
	// A Fusion drive's container lies on two drives: it is left out.
	dev := func(serial, whole string) string {
		return `<dict><key>Device Characteristics</key><dict><key>Product Name</key><string>Disk</string>` +
			`<key>Serial Number</key><string>` + serial + `</string></dict>` +
			`<key>IORegistryEntryChildren</key><array><dict><key>BSD Name</key><string>` + whole + `</string>` +
			`<key>IORegistryEntryChildren</key><array><dict><key>BSD Name</key><string>disk7</string></dict></array>` +
			`</dict></array></dict>`
	}
	disks, err := parseIoregDisks([]byte(`<plist><array>` + dev("A", "disk0") + dev("B", "disk1") + `</array></plist>`))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := disks["disk7"]; ok {
		t.Errorf("disk7 = %+v", disks["disk7"])
	}
	if disks["disk0"].serial != "A" || disks["disk1"].serial != "B" {
		t.Errorf("disks: %+v", disks)
	}
}

// TestMacIdentityID checks that a drive's ID on macOS is the same whether
// smartctl read it or not (a disk not woken is not read), and for an
// internal SSD the same as the one smartctl's identity gave before the
// IORegistry was asked, so that its history carries on.
func TestMacIdentityID(t *testing.T) {
	disks, err := parseIoregDisks(fixture(t, "ioreg-identity-apple-ssd.plist"))
	if err != nil {
		t.Fatal(err)
	}
	dev := Device{Path: "disk3"}
	dev.Info.Model = "APPLE SSD AP0512Z"

	alone := Health{Protocol: ProtocolUnknown}
	applyMacIdentity(&alone, disks["disk3"])
	alone.NotWoken = true
	finish(&alone, dev)

	withSmartctl := Health{Protocol: ProtocolUnknown}
	applyMacIdentity(&withSmartctl, disks["disk3"])
	merge(&withSmartctl, Health{Model: "APPLE SSD AP0512Z", Serial: "FAKESERIAL000001", Protocol: ProtocolNVMe, PercentUsed: new(1), Source: SourceSmartctl})
	finish(&withSmartctl, dev)

	if alone.ID != withSmartctl.ID {
		t.Errorf("ID without smartctl %s, with %s", alone.ID, withSmartctl.ID)
	}
	if want := DeviceID("APPLE SSD AP0512Z", "FAKESERIAL000001", ""); alone.ID != want {
		t.Errorf("ID %s, smartctl's identity gave %s", alone.ID, want)
	}
	if !alone.HasSerial || alone.Model != "APPLE SSD AP0512Z" {
		t.Errorf("identity: %+v", alone)
	}

	// Behind a USB bridge smartctl reads the drive's own serial number;
	// the ID stays the one the OS reports, also while the disk sleeps.
	usb := ioregDisk{model: "WD Elements 25A2", serial: "575833314141", wholeDisk: "disk4"}
	asleep := Health{Protocol: ProtocolUnknown}
	applyMacIdentity(&asleep, usb)
	asleep.NotWoken = true
	finish(&asleep, Device{Path: "disk5"})
	awake := Health{Protocol: ProtocolUnknown}
	applyMacIdentity(&awake, usb)
	merge(&awake, Health{Model: "WDC WD20SDRW-11VUUS0", Serial: "WD-WX12A3456789", Protocol: ProtocolATA, SmartPassed: new(true), Source: SourceSmartctl})
	finish(&awake, Device{Path: "disk6"}) // replugged: another BSD name
	if asleep.ID != awake.ID || awake.Name() != "WDC WD20SDRW-11VUUS0" {
		t.Errorf("USB: asleep %s, awake %s (%s)", asleep.ID, awake.ID, awake.Name())
	}

	// Nothing found: as before, the model and the device name.
	none := Health{Protocol: ProtocolUnknown}
	applyMacIdentity(&none, ioregDisk{})
	finish(&none, dev)
	if none.ID != DeviceID("APPLE SSD AP0512Z", "", "disk3") {
		t.Errorf("not found: %s", none.ID)
	}
}

func TestMacCountersDevice(t *testing.T) {
	if got := macCountersDevice(Device{Path: "disk5"}, ioregDisk{wholeDisk: "disk4"}); got.Path != "disk4" {
		t.Errorf("container: %s", got.Path)
	}
	if got := macCountersDevice(Device{Path: "disk5"}, ioregDisk{}); got.Path != "disk5" {
		t.Errorf("unknown: %s", got.Path)
	}
}
