package health

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// sysBlock and devDir are where block devices are described and opened;
// variables for the tests.
var (
	sysBlock = "/sys/block"
	devDir   = "/dev"
	byIDDir  = "/dev/disk/by-id"
)

// nvmeAdminCmd is struct nvme_passthru_cmd (linux/nvme_ioctl.h), 72 bytes.
type nvmeAdminCmd struct {
	Opcode      uint8
	Flags       uint8
	Rsvd1       uint16
	NSID        uint32
	CDW2        uint32
	CDW3        uint32
	Metadata    uint64
	Addr        uint64
	MetadataLen uint32
	DataLen     uint32
	CDW10       uint32
	CDW11       uint32
	CDW12       uint32
	CDW13       uint32
	CDW14       uint32
	CDW15       uint32
	TimeoutMs   uint32
	Result      uint32
}

// nvmeIoctlAdminCmd is _IOWR('N', 0x41, struct nvme_admin_cmd); the
// direction bits come out the same on every architecture Linux has.
const nvmeIoctlAdminCmd = 0xC0484E41

const (
	nvmeAdminGetLogPage = 0x02
	nvmeAdminIdentify   = 0x06
)

var nvmeName = regexp.MustCompile(`^(nvme\d+)(n\d+)?$`)

func readNative(dev Device) Health {
	h := Health{Device: dev.Path, Protocol: ProtocolUnknown}
	name := filepath.Base(dev.Path)
	dir := filepath.Join(sysBlock, name)
	if _, err := os.Stat(dir); err != nil {
		h.note("The device is not described in sysfs: " + err.Error())
		return h
	}
	if n, err := strconv.ParseInt(readSys(dir, "size"), 10, 64); err == nil && n > 0 {
		h.Capacity = n * 512
	}
	h.Model = cleanString(readSys(dir, "device/vendor") + " " + readSys(dir, "device/model"))
	if strings.HasPrefix(strings.ToUpper(h.Model), "ATA ") {
		h.Model = strings.TrimSpace(h.Model[4:]) // libata's vendor placeholder
	}
	h.Firmware = cleanString(firstNonEmpty(readSys(dir, "device/firmware_rev"), readSys(dir, "device/rev")))
	h.Serial = cleanString(firstNonEmpty(readSys(dir, "device/serial"), vpdSerial(dir), byIDSerial(name, h.Model)))
	h.osIdentity()
	// A disk the kernel has runtime-suspended would be resumed (spun up)
	// by the reads below: leave it alone. A disk in standby by its own
	// timer or hdparm -y is not seen here; it is sent nothing that could
	// spin it up: the ATA commands only after CHECK POWER MODE (see
	// readSATLinux), and the hwmon temperature (drivetemp sends SMART and
	// SCT commands to the drive) only once the disk answered awake, does
	// not rotate, or its I/O counters show it in use.
	if readSys(dir, "device/power/runtime_status") == "suspended" {
		h.Asleep = true
		h.method("runtime-pm")
		h.note(ErrAsleep.Error())
		if strings.EqualFold(dev.Info.Bus, "SATA") {
			h.Protocol = ProtocolATA
		} else if nvmeName.MatchString(name) {
			h.Protocol = ProtocolNVMe
		}
		return h
	}
	if m := nvmeName.FindStringSubmatch(name); m != nil {
		// The NVMe driver's hwmon reads the SMART / Health log: an SSD,
		// nothing to spin up.
		readHwmon(&h, dir)
		readNVMeLinux(&h, m[1], name)
	} else {
		if strings.EqualFold(dev.Info.Bus, "SATA") {
			h.Protocol = ProtocolATA
		}
		// awake is asked once: a second probe would compare the counters
		// with the first one's last sample, taken a moment ago.
		awake := sync.OnceValue(func() bool { return !mayRotate(dev) || blockAwake(name) })
		answered := readSCSIDiskLinux(&h, dev, name, dir, awake)
		if h.Temperature == nil && !h.Asleep && !h.powerUnknown && (answered || awake()) {
			readHwmon(&h, dir)
		}
	}
	if h.HasData() {
		h.Source = SourceNative
	}
	return h
}

// readSCSIDiskLinux reads a SCSI disk (SATA through libata, a drive in a
// USB enclosure) through ATA PASS-THROUGH as root; others are left to
// smartctl, which needs root too. awake reports whether the disk does not
// rotate or is in use (see blockAwake). It returns whether the drive
// answered awake: its power mode was read as active, or it was read as
// one that does not rotate or is in use.
func readSCSIDiskLinux(h *Health, dev Device, name, dir string, awake func() bool) bool {
	if !sdName.MatchString(name) || IsVirtual(dev) {
		h.note("SMART attributes are read through smartctl, which needs root.")
		h.NeedsAdmin = os.Geteuid() != 0
		return false
	}
	h.bridge = usbBridgeLinux(dir)
	if (!h.bridge.IsUSB() || h.bridge.TriesSAT()) && readSATLinux(h, name, awake) {
		return !h.Asleep
	}
	if os.Geteuid() != 0 {
		h.note("SMART attributes are read through smartctl, which needs root.")
		h.NeedsAdmin = true
	}
	return false
}

// readNVMeLinux asks the controller (/dev/nvme0, else the namespace) for
// Identify Controller and the SMART / Health log. Both need root, or a
// kernel that lets the device's group send these commands.
func readNVMeLinux(h *Health, ctrl, ns string) {
	h.Protocol = ProtocolNVMe
	var lastErr error
	for _, path := range []string{filepath.Join(devDir, ctrl), filepath.Join(devDir, ns)} {
		f, err := os.Open(path) //nolint:gosec // G304: a device below /dev named by sysfs
		if err != nil {
			lastErr = err
			continue
		}
		fd := f.Fd()
		id := make([]byte, nvmeIdentifySize)
		if nvmeAdmin(fd, nvmeAdminIdentify, 0, nvmeIdentifyCNSCtl, id) == nil {
			if ident, err := ParseNVMeIdentify(id); err == nil {
				applyNVMeIdentify(h, ident)
				h.method("nvme-identify(" + filepath.Base(path) + ")")
			}
		}
		log := make([]byte, nvmeSMARTLogSize)
		// NUMDL (dwords - 1) in bits 16-31, the log ID in bits 0-7.
		cdw10 := uint32(nvmeSMARTLogSize/4-1)<<16 | nvmeLogSMART
		err = nvmeAdmin(fd, nvmeAdminGetLogPage, 0xFFFFFFFF, cdw10, log)
		_ = f.Close()
		if err != nil {
			lastErr = err
			continue
		}
		l, err := ParseNVMeSMARTLog(log)
		if err != nil {
			lastErr = err
			continue
		}
		applyNVMeLog(h, l)
		h.method("nvme-log(" + filepath.Base(path) + ")")
		return
	}
	if errors.Is(lastErr, os.ErrPermission) || errors.Is(lastErr, unix.EPERM) || errors.Is(lastErr, unix.EACCES) {
		h.NeedsAdmin = true
		h.note("Reading the NVMe health log needs root.")
		return
	}
	if lastErr != nil {
		h.note("The NVMe health log could not be read: " + lastErr.Error())
	}
}

func nvmeAdmin(fd uintptr, opcode uint8, nsid, cdw10 uint32, data []byte) error {
	cmd := nvmeAdminCmd{
		Opcode:    opcode,
		NSID:      nsid,
		Addr:      uint64(uintptr(unsafe.Pointer(&data[0]))), //nolint:gosec // G103: the kernel writes DataLen bytes to data, kept alive below
		DataLen:   uint32(len(data)),
		CDW10:     cdw10,
		TimeoutMs: 5000,
	}
	r, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, nvmeIoctlAdminCmd, uintptr(unsafe.Pointer(&cmd))) //nolint:gosec // G103: cmd is struct nvme_passthru_cmd
	runtime.KeepAlive(data)
	if errno != 0 {
		return errno
	}
	if r != 0 {
		// The command's NVMe status, returned as a positive result.
		return errors.New("NVMe status 0x" + strconv.FormatUint(uint64(r), 16))
	}
	return nil
}

// readHwmon takes the hwmon temperature into h, if there is one.
func readHwmon(h *Health, dir string) {
	if t, ok := hwmonTemp(dir); ok {
		h.Temperature = new(t)
		h.method("hwmon")
	}
}

// hwmonTemp reads the temperature hwmon gives for the device: NVMe drives
// (kernel 5.5) and SATA drives with drivetemp register one, readable by
// every user. temp1_input is in millidegrees.
func hwmonTemp(dir string) (int, bool) {
	patterns := []string{
		"device/hwmon*/temp1_input",
		"device/hwmon/hwmon*/temp1_input",
		"device/device/hwmon/hwmon*/temp1_input",
		"device/device/hwmon*/temp1_input",
	}
	for _, p := range patterns {
		matches, _ := filepath.Glob(filepath.Join(dir, p))
		for _, m := range matches {
			b, err := os.ReadFile(m) //nolint:gosec // G304: a sysfs attribute
			if err != nil {
				continue
			}
			if v, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && v > -60000 && v < 200000 {
				return (v + 500) / 1000, true
			}
		}
	}
	return 0, false
}

// vpdSerial reads the unit serial number VPD page (80h) sysfs exposes for
// SCSI and SATA disks; on most systems only root may read it.
func vpdSerial(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "device", "vpd_pg80")) //nolint:gosec // G304: a sysfs attribute
	if err != nil || len(b) < 4 {
		return ""
	}
	n := int(b[3])
	if 4+n > len(b) {
		n = len(b) - 4
	}
	return string(b[4 : 4+n])
}

// byIDSerial takes the serial from the device's /dev/disk/by-id name,
// which udev makes from bus, model and serial: ata-Samsung_SSD_870_EVO_1TB_S6PX….
func byIDSerial(name, model string) string {
	entries, err := os.ReadDir(byIDDir)
	if err != nil {
		return ""
	}
	modelPart := strings.ReplaceAll(model, " ", "_")
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, "ata-") && !strings.HasPrefix(n, "nvme-") && !strings.HasPrefix(n, "scsi-") && !strings.HasPrefix(n, "usb-") {
			continue
		}
		if strings.Contains(n, "-part") || strings.HasPrefix(n, "nvme-eui") || strings.HasPrefix(n, "scsi-3") {
			continue
		}
		target, err := filepath.EvalSymlinks(filepath.Join(byIDDir, n))
		if err != nil || filepath.Base(target) != name {
			continue
		}
		rest := n[strings.Index(n, "-")+1:]
		if modelPart != "" && strings.HasPrefix(rest, modelPart+"_") {
			return rest[len(modelPart)+1:]
		}
		if _, serial, ok := strings.CutLast(rest, "_"); ok {
			return serial
		}
	}
	return ""
}

func readSys(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a sysfs attribute below the device's directory
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
