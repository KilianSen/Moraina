package health

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"moraina/internal/drive"
)

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fakeSys(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	oldSys, oldDev, oldByID := sysBlock, devDir, byIDDir
	t.Cleanup(func() { sysBlock, devDir, byIDDir = oldSys, oldDev, oldByID })
	sysBlock = filepath.Join(root, "sys", "block")
	devDir = filepath.Join(root, "dev")
	byIDDir = filepath.Join(devDir, "disk", "by-id")

	nvme := filepath.Join(sysBlock, "nvme0n1")
	writeFile(t, filepath.Join(nvme, "size"), "1953525168\n")
	writeFile(t, filepath.Join(nvme, "device", "model"), "Samsung SSD 980 PRO 1TB                 \n")
	writeFile(t, filepath.Join(nvme, "device", "serial"), "S5GX123     \n")
	writeFile(t, filepath.Join(nvme, "device", "firmware_rev"), "5B2QGXA7\n")
	writeFile(t, filepath.Join(nvme, "device", "hwmon1", "temp1_input"), "41850\n")
	// Not devices: the ioctl fails as it would on a non-NVMe file.
	writeFile(t, filepath.Join(devDir, "nvme0"), "")
	writeFile(t, filepath.Join(devDir, "nvme0n1"), "")

	sda := filepath.Join(sysBlock, "sda")
	writeFile(t, filepath.Join(sda, "size"), "1953525168\n")
	writeFile(t, filepath.Join(sda, "device", "vendor"), "ATA     \n")
	writeFile(t, filepath.Join(sda, "device", "model"), "Samsung SSD 870 \n")
	writeFile(t, filepath.Join(sda, "device", "rev"), "2B6Q\n")
	writeFile(t, filepath.Join(sda, "device", "hwmon", "hwmon3", "temp1_input"), "34000\n")
	writeFile(t, filepath.Join(devDir, "sda"), "")
	if err := os.MkdirAll(byIDDir, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"ata-Samsung_SSD_870_S6PT999":       "../../sda",
		"ata-Samsung_SSD_870_S6PT999-part1": "../../sda1",
		"wwn-0x5002538f00000000":            "../../sda",
	} {
		if err := os.Symlink(target, filepath.Join(byIDDir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLinuxSysfsNVMe(t *testing.T) {
	fakeSys(t)
	h := readNative(Device{Path: "/dev/nvme0n1"})
	if h.Model != "Samsung SSD 980 PRO 1TB" || h.Serial != "S5GX123" || h.Firmware != "5B2QGXA7" || h.Capacity != 1953525168*512 {
		t.Errorf("identity: %+v", h)
	}
	if h.Temperature == nil || *h.Temperature != 42 || h.Protocol != ProtocolNVMe || h.Source != SourceNative {
		t.Errorf("temperature %v protocol %s source %q", h.Temperature, h.Protocol, h.Source)
	}
	if len(h.Notes) == 0 {
		t.Error("the failed log read is not explained")
	}
}

func TestLinuxSysfsATA(t *testing.T) {
	fakeSys(t)
	h := readNative(Device{Path: "/dev/sda", Info: drive.Info{Bus: "SATA", Kind: drive.KindSSD}})
	if h.Model != "Samsung SSD 870" || h.Serial != "S6PT999" || h.Firmware != "2B6Q" || h.Protocol != ProtocolATA {
		t.Errorf("identity: %+v", h)
	}
	if h.Temperature == nil || *h.Temperature != 34 {
		t.Errorf("temperature %v", h.Temperature)
	}
	if h.NeedsAdmin != (os.Geteuid() != 0) {
		t.Errorf("needs admin %v", h.NeedsAdmin)
	}
}

// fakeActivity starts the disks' I/O history afresh and has the probe's
// wait call during instead of sleeping.
func fakeActivity(t *testing.T, during func()) {
	t.Helper()
	oldSleep := activitySleep
	t.Cleanup(func() { activitySleep = oldSleep })
	activitySleep = func(time.Duration) { during() }
	diskActivity.mu.Lock()
	diskActivity.last = nil
	diskActivity.mu.Unlock()
}

const idleStat = "  100 0 800 10 50 0 400 5 0 15 15 0 0 0 0 0 0\n"

// A hard disk that may be in standby by its own timer gets no hwmon read
// (drivetemp would ask the drive) unless its I/O counters show it in use.
func TestLinuxHwmonRotatingIdle(t *testing.T) {
	fakeSys(t)
	stat := filepath.Join(sysBlock, "sda", "stat")
	writeFile(t, stat, idleStat)
	fakeActivity(t, func() {})
	h := readNative(Device{Path: "/dev/sda", Info: drive.Info{Bus: "SATA", Kind: drive.KindHDD}})
	if h.Temperature != nil || slices.Contains(h.Methods, "hwmon") {
		t.Errorf("idle hard disk: temperature %v methods %v", h.Temperature, h.Methods)
	}
	// No counters at all: not known to be awake either.
	fakeSys(t)
	fakeActivity(t, func() {})
	h = readNative(Device{Path: "/dev/sda", Info: drive.Info{Bus: "SATA"}})
	if h.Temperature != nil {
		t.Errorf("disk of unknown kind without counters: temperature %v", h.Temperature)
	}
}

func TestLinuxHwmonRotatingInUse(t *testing.T) {
	fakeSys(t)
	stat := filepath.Join(sysBlock, "sda", "stat")
	writeFile(t, stat, idleStat)
	fakeActivity(t, func() { writeFile(t, stat, "  108 0 864 11 50 0 400 5 0 16 16 0 0 0 0 0 0\n") })
	h := readNative(Device{Path: "/dev/sda", Info: drive.Info{Bus: "SATA", Kind: drive.KindHDD}})
	if h.Temperature == nil || *h.Temperature != 34 {
		t.Errorf("hard disk in use: temperature %v", h.Temperature)
	}
}

// An NVMe drive's hwmon is read without a power check.
func TestLinuxHwmonNVMeUngated(t *testing.T) {
	fakeSys(t)
	fakeActivity(t, func() { t.Error("an NVMe drive was probed for activity") })
	h := readNative(Device{Path: "/dev/nvme0n1"})
	if h.Temperature == nil {
		t.Error("no NVMe temperature")
	}
}

func TestVPDSerial(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "device", "vpd_pg80"), "\x00\x80\x00\x08ABCD1234")
	if got := vpdSerial(dir); got != "ABCD1234" {
		t.Errorf("vpdSerial = %q", got)
	}
}

// A runtime-suspended disk is not asked anything (the hwmon read would
// resume it).
func TestLinuxSuspendedLeftAlone(t *testing.T) {
	fakeSys(t)
	writeFile(t, filepath.Join(sysBlock, "sda", "device", "power", "runtime_status"), "suspended\n")
	h := readNative(Device{Path: "/dev/sda", Info: drive.Info{Bus: "SATA"}})
	if !h.Asleep || h.Temperature != nil || h.Protocol != ProtocolATA || h.Model != "Samsung SSD 870" {
		t.Errorf("suspended disk: asleep %v temperature %v protocol %s model %q", h.Asleep, h.Temperature, h.Protocol, h.Model)
	}
}

// A disk in a USB enclosure: sysfs has the USB device's idVendor and
// idProduct some levels above the SCSI device.
func TestUSBBridgeLinux(t *testing.T) {
	root := t.TempDir()
	usb := filepath.Join(root, "devices", "pci0000:00", "0000:00:14.0", "usb2", "2-1")
	scsi := filepath.Join(usb, "2-1:1.0", "host6", "target6:0:0", "6:0:0:0")
	writeFile(t, filepath.Join(usb, "idVendor"), "152d\n")
	writeFile(t, filepath.Join(usb, "idProduct"), "0583\n")
	writeFile(t, filepath.Join(scsi, "model"), "JMS583\n")
	block := filepath.Join(root, "block", "sdb")
	if err := os.MkdirAll(block, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(scsi, filepath.Join(block, "device")); err != nil {
		t.Fatal(err)
	}
	b := usbBridgeLinux(block)
	if b.Kind != BridgeJMicronNVMe || b.SmartctlType() != "sntjmicron" {
		t.Errorf("bridge %+v", b)
	}
	// A SATA disk has no USB device above it.
	ata := filepath.Join(root, "devices", "pci0000:00", "0000:00:17.0", "ata1", "host0", "target0:0:0", "0:0:0:0")
	writeFile(t, filepath.Join(ata, "model"), "WDC\n")
	sda := filepath.Join(root, "block", "sda")
	if err := os.MkdirAll(sda, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(ata, filepath.Join(sda, "device")); err != nil {
		t.Fatal(err)
	}
	if b := usbBridgeLinux(sda); b.IsUSB() {
		t.Errorf("SATA disk: %+v", b)
	}
}
