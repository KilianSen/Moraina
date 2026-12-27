package health

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Device I/O controls and the storage property IDs asked for (winioctl.h,
// ntddstor.h, ntddscsi.h).
const (
	ioctlStorageQueryProperty = 0x002D1400 // FILE_ANY_ACCESS
	ioctlDiskGeometryEx       = 0x000700A0 // FILE_ANY_ACCESS
	ioctlATAPassThrough       = 0x0004D02C // FILE_READ_ACCESS | FILE_WRITE_ACCESS

	propStorageDevice          = 0
	propDeviceProtocolSpecific = 50
	propDeviceTemperature      = 52
	propUnsafeShutdownCount    = 61
	propDeviceEndurance        = 62
	propertyStandardQuery      = 0

	protocolTypeATA  = 2
	protocolTypeNVMe = 3
	// NVMeDataTypeIdentify / AtaDataTypeIdentify and the log page types.
	dataTypeIdentify = 1
	dataTypeLogPage  = 2

	// sizeof(STORAGE_PROTOCOL_SPECIFIC_DATA): ten ULONGs.
	protocolSpecificSize = 40
	// The STORAGE_PROPERTY_QUERY header before AdditionalParameters, and
	// the STORAGE_PROTOCOL_DATA_DESCRIPTOR header before its
	// STORAGE_PROTOCOL_SPECIFIC_DATA.
	queryHeaderSize = 8
)

var storageBusTypes = map[uint32]string{
	1: "SCSI", 2: "ATAPI", 3: "ATA", 7: "USB", 8: "RAID", 10: "SAS", 11: "SATA", 17: "NVMe",
}

// access is how a device handle is opened.
type access struct {
	name  string
	flags uint32
}

var (
	noAccess   = access{"no access", 0}
	readAccess = access{"read", windows.GENERIC_READ}
	rwAccess   = access{"read/write", windows.GENERIC_READ | windows.GENERIC_WRITE}
)

func openDevice(path string, a access) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, a.flags,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, 0, 0)
}

func readNative(dev Device) Health {
	h := Health{Device: dev.Path, Protocol: ProtocolUnknown}
	if !strings.HasPrefix(strings.ToLower(dev.Path), `\\.\physicaldrive`) {
		h.note("The volume does not lie on a single physical disk (spanned, Storage Spaces or virtual): its disks cannot be asked.")
		return h
	}
	hd, err := openDevice(dev.Path, noAccess)
	if err != nil {
		h.note("Could not open " + dev.Path + ": " + err.Error())
		return h
	}
	defer func() { _ = windows.CloseHandle(hd) }()

	bus := ""
	if b, err := storageQuery(hd, propStorageDevice, 1024); err == nil {
		// The class driver answers this from what it read at start-up:
		// nothing reaches the drive.
		bus = applyDescriptor(&h, b)
	}
	noteBus(&h, dev.Path, bus)
	// From here on, the queries reach the drive: a hard disk in standby
	// would spin up for them. Leave a sleeping drive alone.
	asleep, how, mayWake := wakeCheck(&h, dev, hd, bus != "NVMe")
	if asleep || h.NotWoken {
		h.Asleep = asleep
		h.method("power-state(" + how + ")")
		if asleep {
			h.note(ErrAsleep.Error())
		}
		switch bus {
		case "NVMe":
			h.Protocol = ProtocolNVMe
		case "SATA", "ATA":
			h.Protocol = ProtocolATA
		}
		return h
	}
	// A disk behind a USB bridge whose power mode is not known yet is
	// asked nothing the bridge may pass on to it before satRead's CHECK
	// POWER MODE says it is awake.
	gated := usbGated(h.bridge, mayWake)
	if !gated {
		readProperties(&h, hd)
	}
	if bus == "NVMe" {
		readNVMeWindows(&h, dev.Path, hd)
	} else {
		readATAWindows(&h, dev.Path, hd, mayWake)
	}
	if gated && h.HasData() {
		// satRead found it awake and read it.
		readProperties(&h, hd)
	}
	if h.HasData() {
		h.Source = SourceNative
	}
	return h
}

// usbGated reports whether a drive behind a USB bridge may be asleep for
// all that is known (mayWake false): then only satRead, which asks CHECK
// POWER MODE first, sends it anything.
func usbGated(b Bridge, mayWake bool) bool {
	return b.IsUSB() && !mayWake
}

// readProperties asks the storage stack for the capacity, temperature,
// unsafe shutdowns and endurance. These queries may reach the drive.
func readProperties(h *Health, hd windows.Handle) {
	if b, err := ioctl(hd, ioctlDiskGeometryEx, nil, 256); err == nil && len(b) >= 32 {
		if n := int64(binary.LittleEndian.Uint64(b[24:])); n > 0 {
			h.Capacity = n
		}
	}
	if b, err := storageQuery(hd, propDeviceTemperature, 512); err == nil {
		if applyTemperature(h, b) {
			h.method("temperature-property")
		}
	}
	if b, err := storageQuery(hd, propUnsafeShutdownCount, 64); err == nil && len(b) >= 12 {
		h.UnsafeShutdowns = new(int64(binary.LittleEndian.Uint32(b[8:])))
		h.method("unsafe-shutdown-property")
	}
	if b, err := storageQuery(hd, propDeviceEndurance, 128); err == nil {
		if applyEndurance(h, b) {
			h.method("endurance-property")
		}
	}
}

var procGetDevicePowerState = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetDevicePowerState")

// noteBus records what the bus says about reaching the drive: the USB
// bridge (named by the Plug and Play tree; nothing reaches the bridge),
// or a RAID controller.
func noteBus(h *Health, path, bus string) {
	switch bus {
	case "USB":
		if b, err := usbBridgeOf(path); err == nil {
			h.bridge = b
		} else {
			h.bridge = Bridge{Kind: BridgeUnknown}
		}
	case "RAID":
		h.behind = behindRAID
	}
}

// sleeping reports whether the drive is powered down or in standby, asked
// in ways that do not wake it, and how that was found out:
//
//   - GetDevicePowerState asks the power manager for the device's power
//     state (D0 working, else a low-power state). It sends nothing to the
//     drive (smartmontools uses it for -n standby on Windows for the same
//     reason) and works with the no-access handle. It sees a disk that
//     Windows powered down ("turn off hard disk after"), and an NVMe drive
//     in D3, but not a disk that went to standby on its own timer: Windows
//     still has that one in D0.
//   - Elevated (a read/write handle opens), CHECK POWER MODE (ATA E5h, no
//     data) through ATA pass-through asks the drive itself; the ATA
//     standard has it answer without spinning up. Sent only to a drive
//     that is in D0, so the storage stack has no reason to power it up,
//     and only to ATA drives (an NVMe drive or USB bridge rejects it).
//
// Unelevated, a hard disk asleep by its own timer cannot be told apart;
// Windows' own power plan, the usual way disks spin down, is seen. An
// NVMe drive's autonomous low-power states (APST) are left to the drive:
// the health log page is an admin command, which the NVMe standard lets
// the controller answer without leaving a non-operational state, and
// there is nothing to spin up.
//
// unsure is true when the drive could not be asked, for lack of rights or
// because CHECK POWER MODE gave no usable answer: then readNative reads a
// hard disk only if its I/O counters show it in use (see activity).
func sleeping(path string, hd windows.Handle, ata bool) (asleep bool, how string, unsure bool) {
	if on, ok := devicePowerOn(hd); ok && !on {
		return true, "device", false
	}
	if !ata {
		return false, "", false
	}
	rh, err := openDevice(path, rwAccess)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return false, "denied", true
		}
		return false, "", false
	}
	defer func() { _ = windows.CloseHandle(rh) }()
	return powerAnswer(ataCheckPowerMode(rh))
}

// powerAnswer reads the outcome of CHECK POWER MODE for sleeping. Any
// failure, the driver not passing the command on or handing back no
// registers (RST, RAID and bridge drivers echoing the input), leaves the
// power mode unknown (unsure).
func powerAnswer(mode byte, err error) (asleep bool, how string, unsure bool) {
	if err != nil {
		return false, "", true
	}
	return ataStandby(mode), "check-power-mode", false
}

// wakeCheck asks whether the drive is asleep (see sleeping) and whether it
// may be asked although its power mode is not known (mayWake: it does not
// rotate, or is known to be awake); see wakeDecision.
func wakeCheck(h *Health, dev Device, hd windows.Handle, ata bool) (asleep bool, how string, mayWake bool) {
	asleep, how, unsure := sleeping(dev.Path, hd, ata)
	return wakeDecision(h, dev, asleep, how, unsure, func() bool {
		return diskActivity.awake(dev.Path, func() (ioCounters, error) { return diskCounters(hd) }, time.Sleep)
	})
}

// wakeDecision decides from sleeping's answer how readNative goes on. A
// hard disk whose power mode could not be read (no rights, or a driver
// that does not pass CHECK POWER MODE on) and whose I/O counters show it
// idle (awake false) is marked NotWoken: one in standby by its own timer
// cannot be told from one that is awake, so it is read only when it is in
// use.
//
// Behind a USB bridge, ATA pass-through failing (elevated) says nothing:
// the bridge takes ATA commands wrapped in SCSI instead, and satRead asks
// it CHECK POWER MODE that way. A disk in use (awake) is read whatever
// the answer; an idle one only if the answer is "active" (mayWake false:
// readNative sends nothing else first, see usbGated). A bridge that takes
// no ATA commands at all has none to spin the disk up with.
func wakeDecision(h *Health, dev Device, asleep bool, how string, unsure bool, awake func() bool) (bool, string, bool) {
	mayWake := !mayRotate(dev) || (how == "check-power-mode" && !asleep)
	if asleep || !unsure || !mayRotate(dev) {
		return asleep, how, mayWake
	}
	if h.bridge.IsUSB() && how != "denied" {
		return false, how, awake()
	}
	if awake() {
		return false, how, true
	}
	h.NotWoken = true
	h.note(notWokenNote(how == "denied"))
	return false, "unknown", false
}

// notWokenNote explains a disk not read lest it spin up: Windows tells
// its power mode only administrators (denied), or its driver does not.
func notWokenNote(denied bool) string {
	if denied {
		return "Not read: the disk may be in standby, which Windows tells only administrators, and reading it could spin it up. It is read while it is in use, or as administrator."
	}
	return "Not read: the disk may be in standby, which its driver does not tell, and reading it could spin it up. It is read while it is in use."
}

// devicePowerOn asks GetDevicePowerState whether the device is in its
// working state (D0); ok is false if it could not tell.
func devicePowerOn(hd windows.Handle) (on, ok bool) {
	var fOn int32 = 1
	r, _, _ := procGetDevicePowerState.Call(uintptr(hd), uintptr(unsafe.Pointer(&fOn)))
	return fOn != 0, r != 0
}

// withAccess runs fn with a handle opened with no access (hd), and again
// with read access if that failed other than as unsupported. It returns the access that worked.
func withAccess(path string, hd windows.Handle, fn func(windows.Handle) error) (access, error) {
	err := fn(hd)
	if err == nil {
		return noAccess, nil
	}
	if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
		// The driver does not do this at all, whatever the rights.
		return access{}, err
	}
	rh, oerr := openDevice(path, readAccess)
	if oerr != nil {
		if errors.Is(oerr, windows.ERROR_ACCESS_DENIED) {
			return access{}, errors.Join(err, errNeedsAdmin)
		}
		return access{}, err
	}
	defer func() { _ = windows.CloseHandle(rh) }()
	if err := fn(rh); err != nil {
		return access{}, err
	}
	return readAccess, nil
}

func readNVMeWindows(h *Health, path string, hd windows.Handle) {
	h.Protocol = ProtocolNVMe
	var id []byte
	if a, err := withAccess(path, hd, func(x windows.Handle) (err error) {
		id, err = protocolQuery(x, protocolTypeNVMe, dataTypeIdentify, nvmeIdentifyCNSCtl, 0, nvmeIdentifySize)
		return err
	}); err == nil {
		if ident, err := ParseNVMeIdentify(id); err == nil {
			applyNVMeIdentify(h, ident)
			h.method("nvme-identify(" + a.name + ")")
		}
	}
	var log []byte
	a, err := withAccess(path, hd, func(x windows.Handle) (err error) {
		log, err = protocolQuery(x, protocolTypeNVMe, dataTypeLogPage, nvmeLogSMART, 0, nvmeSMARTLogSize)
		return err
	})
	if err != nil {
		if errors.Is(err, errNeedsAdmin) {
			h.NeedsAdmin = true
		}
		h.note("The NVMe health log could not be read: " + errText(err))
		return
	}
	l, err := ParseNVMeSMARTLog(log)
	if err != nil {
		h.note("The NVMe health log could not be read: " + err.Error())
		return
	}
	applyNVMeLog(h, l)
	h.method("nvme-log(" + a.name + ")")
}

// readATAWindows reads an ATA (SATA) drive: IDENTIFY and the Device
// Statistics log through the storage stack's protocol queries, which work
// unelevated where the driver supports them (storahci does; RAID drivers
// and USB bridges often do not), then SMART through ATA pass-through, which
// needs a read/write handle (administrator).
//
// mayWake: the drive may be asked although its power mode is not known
// (see satRead).
func readATAWindows(h *Health, path string, hd windows.Handle, mayWake bool) {
	if usbGated(h.bridge, mayWake) {
		// The protocol queries may reach the disk: satRead asks CHECK
		// POWER MODE first.
		readATASMARTWindows(h, path, mayWake)
		return
	}
	sectorSize := 512
	var idb []byte
	if a, err := withAccess(path, hd, func(x windows.Handle) (err error) {
		idb, err = protocolQuery(x, protocolTypeATA, dataTypeIdentify, 0, 0, ataSectorSize)
		return err
	}); err == nil {
		if id, err := ParseATAIdentify(idb); err == nil && id.Model != "" {
			h.Protocol = ProtocolATA
			sectorSize = id.SectorSize
			if h.Firmware == "" {
				h.Firmware = id.Firmware
			}
			if h.Serial == "" {
				h.Serial = id.Serial
			}
			h.method("ata-identify(" + a.name + ")")
		}
	}
	stats := false
	for _, page := range []int{devStatGeneral, devStatErrors, devStatTemperature, devStatTransport, devStatSolidState} {
		var b []byte
		if _, err := withAccess(path, hd, func(x windows.Handle) (err error) {
			b, err = protocolQuery(x, protocolTypeATA, dataTypeLogPage, ataLogDeviceStats, uint32(page), ataSectorSize)
			return err
		}); err != nil {
			if page == devStatGeneral {
				break // no log through this driver
			}
			continue
		}
		if len(b) > devStatPageNumberAt && int(b[devStatPageNumberAt]) == page && ApplyDeviceStatsPage(h, b, sectorSize) {
			stats = true
		}
	}
	if stats {
		h.Protocol = ProtocolATA
		h.method(methodDeviceStats)
	}
	readATASMARTWindows(h, path, mayWake)
}

// readATASMARTWindows reads SMART through ATA pass-through, or SAT behind
// a USB bridge, on a read/write handle (administrator).
func readATASMARTWindows(h *Health, path string, mayWake bool) {
	rh, err := openDevice(path, rwAccess)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			h.NeedsAdmin = true
			h.note("Reading the SMART attributes needs administrator rights.")
		} else {
			h.note("SMART: " + err.Error())
		}
		return
	}
	defer func() { _ = windows.CloseHandle(rh) }()
	if usbGated(h.bridge, mayWake) {
		// Its power mode is not known: SMART READ DATA through ATA
		// pass-through could spin it up, so satRead asks CHECK POWER MODE
		// first. A bridge that takes no SAT is sent nothing.
		if h.bridge.TriesSAT() {
			readSATWindows(h, rh, mayWake)
		}
		return
	}
	data, err := ataSMART(rh, 0xD0)
	if err != nil && h.bridge.TriesSAT() {
		// USB bridges take ATA commands wrapped in SCSI (SAT) instead.
		readSATWindows(h, rh, mayWake)
		return
	}
	if err != nil {
		h.note("SMART could not be read through ATA pass-through (common behind RAID and SAS controllers and USB bridges): " + err.Error())
		return
	}
	thresh, _ := ataSMART(rh, 0xD1)
	attrs, err := ParseATASMART(data, thresh)
	if err != nil {
		h.note("SMART data: " + err.Error())
		return
	}
	if ok, err := ataSMARTStatus(rh); err == nil {
		h.SmartPassed = new(ok)
	}
	applyATA(h, attrs, isSSDATA(attrs), true)
	h.method("ata-smart(read/write)")
}

// readSATWindows reads a drive behind a USB bridge through SCSI ATA
// PASS-THROUGH (see satRead) on the read/write handle rh.
func readSATWindows(h *Health, rh windows.Handle, mayWake bool) {
	applySAT(h, scsiTransport(rh), mayWake)
}

// applySAT reads a drive behind a USB bridge through send (see satRead)
// and records the outcome in h. A power mode the bridge does not report
// (mayWake false: the disk showed no I/O) leaves h.powerUnknown set: Read
// then asks it nothing more, smartctl included, and explains.
func applySAT(h *Health, send satTransport, mayWake bool) {
	asleep, err := satRead(h, send, mayWake)
	switch {
	case asleep:
		h.Asleep = true
		h.method("power-state(sat-check-power-mode)")
		h.note(ErrAsleep.Error())
	case errors.Is(err, errPowerUnknown):
		h.powerUnknown = true
		h.method("power-state(unknown)")
	case err != nil:
		h.behind = behindBridge
	}
}

func errText(err error) string {
	if errors.Is(err, errNeedsAdmin) {
		return "needs administrator rights."
	}
	return err.Error()
}

func ioctl(h windows.Handle, code uint32, in []byte, outSize int) ([]byte, error) {
	out := make([]byte, outSize)
	var n uint32
	var inp *byte
	if len(in) > 0 {
		inp = &in[0]
	}
	if err := windows.DeviceIoControl(h, code, inp, uint32(len(in)), &out[0], uint32(len(out)), &n, nil); err != nil {
		return nil, err
	}
	return out[:n], nil
}

func storageQuery(h windows.Handle, property uint32, size int) ([]byte, error) {
	var in [12]byte
	binary.LittleEndian.PutUint32(in[0:], property)
	binary.LittleEndian.PutUint32(in[4:], propertyStandardQuery)
	b, err := ioctl(h, ioctlStorageQueryProperty, in[:], size)
	if err != nil {
		return nil, err
	}
	if len(b) < 8 {
		return nil, errors.New("short storage descriptor")
	}
	return b, nil
}

// protocolQuery asks StorageDeviceProtocolSpecificProperty for a protocol
// data structure (an NVMe log page or Identify, an ATA log page or
// IDENTIFY DEVICE) and returns its dataLen bytes.
func protocolQuery(h windows.Handle, protocol, dataType, value, subValue uint32, dataLen int) ([]byte, error) {
	buf := make([]byte, queryHeaderSize+protocolSpecificSize+dataLen)
	binary.LittleEndian.PutUint32(buf[0:], propDeviceProtocolSpecific)
	binary.LittleEndian.PutUint32(buf[4:], propertyStandardQuery)
	p := buf[queryHeaderSize:]
	binary.LittleEndian.PutUint32(p[0:], protocol)
	binary.LittleEndian.PutUint32(p[4:], dataType)
	binary.LittleEndian.PutUint32(p[8:], value)
	binary.LittleEndian.PutUint32(p[12:], subValue)
	binary.LittleEndian.PutUint32(p[16:], protocolSpecificSize) // ProtocolDataOffset
	binary.LittleEndian.PutUint32(p[20:], uint32(dataLen))
	var n uint32
	if err := windows.DeviceIoControl(h, ioctlStorageQueryProperty, &buf[0], uint32(len(buf)), &buf[0], uint32(len(buf)), &n, nil); err != nil {
		return nil, err
	}
	return protocolData(buf[:n], dataLen)
}

// protocolData extracts the data of a STORAGE_PROTOCOL_DATA_DESCRIPTOR:
// Version, Size, then the STORAGE_PROTOCOL_SPECIFIC_DATA whose offset is
// relative to its own start.
func protocolData(b []byte, want int) ([]byte, error) {
	if len(b) < queryHeaderSize+protocolSpecificSize {
		return nil, errors.New("short protocol data descriptor")
	}
	p := b[queryHeaderSize:]
	off := int(binary.LittleEndian.Uint32(p[16:]))
	n := int(binary.LittleEndian.Uint32(p[20:]))
	if off < protocolSpecificSize || n <= 0 || queryHeaderSize+off+n > len(b) {
		return nil, errors.New("protocol data out of range")
	}
	return b[queryHeaderSize+off : queryHeaderSize+off+min(n, want)], nil
}

// applyDescriptor reads a STORAGE_DEVICE_DESCRIPTOR: the vendor, product,
// revision and serial strings (given as offsets) and the bus type.
func applyDescriptor(h *Health, b []byte) string {
	if len(b) < 32 {
		return ""
	}
	str := func(at int) string {
		off := binary.LittleEndian.Uint32(b[at:])
		if off == 0 || int(off) >= len(b) {
			return ""
		}
		s := b[off:]
		if i := bytes.IndexByte(s, 0); i >= 0 {
			s = s[:i]
		}
		return cleanString(string(s))
	}
	vendor, product := str(12), str(16)
	h.Model = cleanString(vendor + " " + product)
	h.Firmware = str(20)
	h.Serial = str(24)
	h.osIdentity()
	return storageBusTypes[binary.LittleEndian.Uint32(b[28:])]
}

// applyTemperature reads a STORAGE_TEMPERATURE_DATA_DESCRIPTOR: Version,
// Size, CriticalTemperature, WarningTemperature (SHORT, °C), InfoCount,
// then STORAGE_TEMPERATURE_INFO entries of 16 bytes (Index, Temperature,
// ...) from offset 24. Index 0 is the device's overall temperature.
func applyTemperature(h *Health, b []byte) bool {
	if len(b) < 24 {
		return false
	}
	crit := int(int16(binary.LittleEndian.Uint16(b[8:])))
	warn := int(int16(binary.LittleEndian.Uint16(b[10:])))
	count := int(binary.LittleEndian.Uint16(b[12:]))
	if warn > 0 && warn < 200 {
		h.TempWarning = new(warn)
	}
	if crit > 0 && crit < 200 {
		h.TempCritical = new(crit)
	}
	for i := range count {
		at := 24 + 16*i
		if at+16 > len(b) {
			break
		}
		t := int(int16(binary.LittleEndian.Uint16(b[at+2:])))
		if t > -60 && t < 200 && t != 0 {
			h.Temperature = new(t)
			return true
		}
	}
	return false
}

// applyEndurance reads a STORAGE_HW_ENDURANCE_DATA_DESCRIPTOR: Version,
// Size, then ValidFields, GroupId, Flags, LifePercentage (ULONG), and two
// 16-byte counters of bytes read and written.
func applyEndurance(h *Health, b []byte) bool {
	if len(b) < 8+16+32 {
		return false
	}
	valid := binary.LittleEndian.Uint32(b[8:])
	life := int(binary.LittleEndian.Uint32(b[20:]))
	got := false
	// ValidFields: bit 0 LifePercentage, bit 1 BytesReadCount, bit 2
	// ByteWriteCount.
	if valid&1 != 0 && life <= 255 {
		h.PercentUsed = new(life)
		h.WearSource = "windows-endurance"
		got = true
	}
	if valid&2 != 0 {
		h.DataRead = new(int64(u128(b[24:])))
		got = true
	}
	if valid&4 != 0 {
		h.DataWritten = new(int64(u128(b[40:])))
		got = true
	}
	return got
}

// ATA_PASS_THROUGH_EX: Length, AtaFlags (USHORT), PathId, TargetId, Lun,
// ReservedAsUchar, DataTransferLength, TimeOutValue, ReservedAsUlong
// (ULONG), DataBufferOffset (ULONG_PTR), PreviousTaskFile[8],
// CurrentTaskFile[8].
var (
	ptrSize       = int(unsafe.Sizeof(uintptr(0)))
	ataPTOffset   = (20 + ptrSize - 1) / ptrSize * ptrSize // DataBufferOffset, aligned
	ataPTTaskFile = ataPTOffset + ptrSize + 8              // CurrentTaskFile
	ataPTSize     = ataPTTaskFile + 8
)

const (
	ataFlagsDRDYRequired = 1
	ataFlagsDataIn       = 2
)

// ataPassThrough sends a SMART command; it returns the data read and the
// task file after the command.
func ataPassThrough(h windows.Handle, features byte, dataIn bool) ([]byte, [8]byte, error) {
	// Sector count 1, LBA low 1, LBA mid and high the SMART signature.
	return ataCommand(h, ataCmdSMART, [5]byte{features, 1, 1, 0x4F, 0xC2}, dataIn)
}

// ataCheckPowerMode sends CHECK POWER MODE (E5h, no data) and returns the
// power mode the drive answers in the sector count register.
func ataCheckPowerMode(h windows.Handle) (byte, error) {
	_, tf, err := ataCommand(h, ataCmdCheckPowerMode, [5]byte{0, powerModeSeed}, false)
	if err != nil {
		return 0, err
	}
	return powerModeOf(tf)
}

// powerModeOf reads CHECK POWER MODE's answer from the returned task file.
func powerModeOf(tf [8]byte) (byte, error) {
	if tf[1] == powerModeSeed {
		return 0, errNoRegisters
	}
	return tf[1], nil
}

// ataCommand sends an ATA command with the given features, sector count
// and LBA low, mid and high registers (regs); it reads one sector if
// dataIn. Only these are ever sent: SMART READ DATA / THRESHOLDS /
// RETURN STATUS / READ LOG, CHECK POWER MODE, and SMART EXECUTE OFF-LINE
// IMMEDIATE in its background modes (selftest_windows.go).
func ataCommand(h windows.Handle, command byte, regs [5]byte, dataIn bool) ([]byte, [8]byte, error) {
	var tf [8]byte
	dataLen := 0
	flags := uint16(ataFlagsDRDYRequired)
	if dataIn {
		dataLen = ataSectorSize
		flags |= ataFlagsDataIn
	}
	buf := make([]byte, ataPTSize+dataLen)
	binary.LittleEndian.PutUint16(buf[0:], uint16(ataPTSize))
	binary.LittleEndian.PutUint16(buf[2:], flags)
	binary.LittleEndian.PutUint32(buf[8:], uint32(dataLen))
	binary.LittleEndian.PutUint32(buf[12:], 10) // seconds
	if ptrSize == 8 {
		binary.LittleEndian.PutUint64(buf[ataPTOffset:], uint64(ataPTSize))
	} else {
		binary.LittleEndian.PutUint32(buf[ataPTOffset:], uint32(ataPTSize))
	}
	cur := buf[ataPTTaskFile:]
	copy(cur[:5], regs[:])
	cur[5] = 0xA0 // device
	cur[6] = command
	var n uint32
	if err := windows.DeviceIoControl(h, ioctlATAPassThrough, &buf[0], uint32(len(buf)), &buf[0], uint32(len(buf)), &n, nil); err != nil {
		return nil, tf, err
	}
	copy(tf[:], buf[ataPTTaskFile:ataPTTaskFile+8])
	if !dataIn && !registersReturned(tf, command) {
		// The answer of a no-data command is in the registers; a data
		// read is checked by its checksum instead, so a driver that does
		// not return registers can still deliver it.
		return nil, tf, errNoRegisters
	}
	if tf[6]&0x01 != 0 { // status register: ERR
		return nil, tf, errors.New("the drive rejected the command")
	}
	if !dataIn {
		return nil, tf, nil
	}
	return buf[ataPTSize:], tf, nil
}

// ataSMART reads a 512-byte SMART sector: 0xD0 data, 0xD1 thresholds.
func ataSMART(h windows.Handle, features byte) ([]byte, error) {
	b, _, err := ataPassThrough(h, features, true)
	return b, err
}

// ataSMARTStatus asks SMART RETURN STATUS: the drive answers in LBA mid
// and high, 4Fh/C2h when fine, F4h/2Ch when a threshold is exceeded.
func ataSMARTStatus(h windows.Handle) (bool, error) {
	_, tf, err := ataPassThrough(h, 0xDA, false)
	if err != nil {
		return false, err
	}
	return smartStatusOf(tf)
}
