package health

import (
	"errors"
	"strconv"
)

// SAT: SCSI / ATA Translation (INCITS T10 SAT-2 and later). USB-to-SATA
// bridges (USB Mass Storage "bulk-only" and UAS alike), libata on Linux and
// many SAS HBAs take ATA commands wrapped in the SCSI ATA PASS-THROUGH
// commands, (16) with operation code 85h and (12) with A1h, and hand the
// drive's registers back in the sense data when asked (CK_COND).
//
// Only these ATA commands are ever wrapped (satAllowed): IDENTIFY DEVICE,
// CHECK POWER MODE, and SMART READ DATA, READ THRESHOLDS and RETURN STATUS.
// None of them writes anything, starts a test or changes a setting.

// ATA PASS-THROUGH operation codes.
const (
	satOp16 = 0x85
	satOp12 = 0xA1
)

// The PROTOCOL field (byte 1, bits 4:1).
const (
	satProtoNonData = 3
	satProtoPIOIn   = 4
)

// Byte 2 flags.
const (
	satCkCond    = 1 << 5 // return the registers in the sense data
	satTDirIn    = 1 << 3 // data from the device
	satByteBlock = 1 << 2 // the transfer length is in blocks
	satTLenCount = 2      // T_LENGTH: the transfer length is in the COUNT field
)

// ATA commands and SMART features sent through SAT.
const (
	ataCmdIdentify      = 0xEC
	smartReadData       = 0xD0
	smartReadThresholds = 0xD1
	smartReturnStatus   = 0xDA
)

// satCommand is one ATA command to wrap: the command and its registers.
type satCommand struct {
	Command  byte
	Features byte
	Count    byte
	LBALow   byte
	LBAMid   byte
	LBAHigh  byte
	// DataIn: the command reads one 512-byte sector (PIO data-in);
	// otherwise it has no data and its answer is in the registers.
	DataIn bool
}

// The only commands SAT ever sends.
var (
	satIdentify     = satCommand{Command: ataCmdIdentify, Count: 1, DataIn: true}
	satCheckPower   = satCommand{Command: ataCmdCheckPowerMode, Count: powerModeSeed}
	satSMARTData    = satCommand{Command: ataCmdSMART, Features: smartReadData, Count: 1, LBALow: 1, LBAMid: 0x4F, LBAHigh: 0xC2, DataIn: true}
	satSMARTThresh  = satCommand{Command: ataCmdSMART, Features: smartReadThresholds, Count: 1, LBALow: 1, LBAMid: 0x4F, LBAHigh: 0xC2, DataIn: true}
	satSMARTStatus  = satCommand{Command: ataCmdSMART, Features: smartReturnStatus, LBAMid: 0x4F, LBAHigh: 0xC2}
	errSATForbidden = errors.New("not a read-only command: refused")
)

// satAllowed reports whether c is one of the read-only commands above.
func satAllowed(c satCommand) bool {
	switch c {
	case satIdentify, satCheckPower, satSMARTData, satSMARTThresh, satSMARTStatus:
		return true
	}
	return false
}

// satCDB16 builds ATA PASS-THROUGH (16) for c (SAT-4, 12.2.2): byte 1
// MULTIPLE_COUNT, PROTOCOL, EXTEND (0: a 28-bit command); byte 2 OFF_LINE,
// CK_COND, T_TYPE, T_DIR, BYTE_BLOCK, T_LENGTH; then FEATURES, COUNT and
// LBA as (15:8, 7:0) pairs, DEVICE, COMMAND, CONTROL.
func satCDB16(c satCommand) ([16]byte, error) {
	var cdb [16]byte
	if !satAllowed(c) {
		return cdb, errSATForbidden
	}
	cdb[0] = satOp16
	cdb[1], cdb[2] = satFlags(c)
	cdb[4] = c.Features
	cdb[6] = c.Count
	cdb[8] = c.LBALow
	cdb[10] = c.LBAMid
	cdb[12] = c.LBAHigh
	cdb[13] = 0xA0 // DEVICE: the obsolete bits set, as drives expect
	cdb[14] = c.Command
	return cdb, nil
}

// satCDB12 builds ATA PASS-THROUGH (12): the same fields, 8 bits each. Some
// bridges know only this one; on others, A1h is a CD burner's BLANK, so it
// is tried only after (16) was rejected as unknown.
func satCDB12(c satCommand) ([12]byte, error) {
	var cdb [12]byte
	if !satAllowed(c) {
		return cdb, errSATForbidden
	}
	cdb[0] = satOp12
	cdb[1], cdb[2] = satFlags(c)
	cdb[3] = c.Features
	cdb[4] = c.Count
	cdb[5] = c.LBALow
	cdb[6] = c.LBAMid
	cdb[7] = c.LBAHigh
	cdb[8] = 0xA0
	cdb[9] = c.Command
	return cdb, nil
}

func satFlags(c satCommand) (byte, byte) {
	if c.DataIn {
		return satProtoPIOIn << 1, satTDirIn | satByteBlock | satTLenCount
	}
	return satProtoNonData << 1, satCkCond
}

// ataRegs are the registers a drive answered with.
type ataRegs struct {
	Error, Count, LBALow, LBAMid, LBAHigh, Device, Status byte
}

// Sense keys and the additional sense code SAT uses.
const (
	senseRecovered      = 0x01
	senseIllegalRequest = 0x05
	senseAbortedCommand = 0x0B
	// ASC/ASCQ 00h/1Dh: ATA PASS-THROUGH INFORMATION AVAILABLE.
	ascATAInfo  = 0x00
	ascqATAInfo = 0x1D
	// ASC 20h: INVALID COMMAND OPERATION CODE.
	ascInvalidOpcode = 0x20
)

var (
	errSATUnsupported = errors.New("the device does not take ATA pass-through")
	errSATNoRegisters = errors.New("the device did not return the drive's registers")
)

// senseError describes sense data that is not a pass-through answer.
type senseError struct{ key, asc, ascq byte }

func (e senseError) Error() string {
	return "SCSI sense key " + strconv.Itoa(int(e.key)) + ", ASC/ASCQ " +
		strconv.FormatUint(uint64(e.asc), 16) + "/" + strconv.FormatUint(uint64(e.ascq), 16)
}

// senseKey returns the sense key and additional sense code of sense data in
// either format (SPC-4 4.5).
func senseKey(sense []byte) (key, asc, ascq byte, ok bool) {
	if len(sense) < 1 {
		return 0, 0, 0, false
	}
	switch sense[0] & 0x7F {
	case 0x72, 0x73: // descriptor format
		if len(sense) < 4 {
			return 0, 0, 0, false
		}
		return sense[1] & 0x0F, sense[2], sense[3], true
	case 0x70, 0x71: // fixed format
		if len(sense) < 14 {
			return 0, 0, 0, false
		}
		return sense[2] & 0x0F, sense[12], sense[13], true
	}
	return 0, 0, 0, false
}

// satRegisters reads the drive's registers from the sense data of a
// command sent with CK_COND: the ATA Status Return descriptor (code 09h)
// of descriptor-format sense, or, in fixed format, the INFORMATION and
// COMMAND-SPECIFIC INFORMATION fields (SAT-4 12.2.6).
func satRegisters(sense []byte) (ataRegs, error) {
	var r ataRegs
	if len(sense) == 0 {
		return r, errSATNoRegisters
	}
	switch sense[0] & 0x7F {
	case 0x72, 0x73:
		if len(sense) < 8 {
			return r, errSATNoRegisters
		}
		n := min(8+int(sense[7]), len(sense))
		for at := 8; at+2 <= n; {
			code, l := sense[at], int(sense[at+1])
			if at+2+l > n {
				break
			}
			if code == 0x09 && l >= 12 {
				d := sense[at : at+14]
				r.Error, r.Count = d[3], d[5]
				r.LBALow, r.LBAMid, r.LBAHigh = d[7], d[9], d[11]
				r.Device, r.Status = d[12], d[13]
				return r, nil
			}
			at += 2 + l
		}
	case 0x70, 0x71:
		if len(sense) < 12 {
			return r, errSATNoRegisters
		}
		key, asc, ascq, _ := senseKey(sense)
		if key != senseRecovered || asc != ascATAInfo || ascq != ascqATAInfo {
			return r, errSATNoRegisters
		}
		r.Error, r.Status, r.Device, r.Count = sense[3], sense[4], sense[5], sense[6]
		r.LBALow, r.LBAMid, r.LBAHigh = sense[9], sense[10], sense[11]
		return r, nil
	}
	return r, errSATNoRegisters
}

// satCheck interprets the outcome of a pass-through command: the SCSI
// status (2: CHECK CONDITION) and sense data. A rejected operation code
// means the bridge does not translate at all; ABORTED COMMAND with the ATA
// error bit is the drive refusing the command.
func satCheck(c satCommand, scsiStatus byte, sense []byte) (ataRegs, error) {
	if scsiStatus == 0 {
		if c.DataIn {
			return ataRegs{}, nil
		}
		// No-data commands are sent with CK_COND: without sense data the
		// registers were not returned.
		return ataRegs{}, errSATNoRegisters
	}
	key, asc, ascq, ok := senseKey(sense)
	if !ok {
		return ataRegs{}, errSATUnsupported
	}
	switch {
	case key == senseIllegalRequest && asc == ascInvalidOpcode:
		return ataRegs{}, errSATUnsupported
	case key == senseRecovered, key == 0: // RECOVERED ERROR (00h/1Dh), NO SENSE
		r, err := satRegisters(sense)
		if err != nil {
			if c.DataIn {
				return ataRegs{}, nil
			}
			return r, err
		}
		if r.Status&0x01 != 0 { // ERR
			return r, errors.New("the drive rejected the command")
		}
		if !c.DataIn && !ataReady(r.Status) {
			// DRDY clear or BSY set: not the drive's answer (a bridge
			// handing back zeros or its input), so the registers, CHECK
			// POWER MODE's count among them, say nothing.
			return r, errSATNoRegisters
		}
		return r, nil
	case key == senseAbortedCommand:
		if r, err := satRegisters(sense); err == nil && r.Status&0x01 != 0 {
			return r, errors.New("the drive rejected the command")
		}
	}
	return ataRegs{}, senseError{key, asc, ascq}
}

// satTransport sends one SCSI command to the device and returns its SCSI
// status and sense data; data, if not nil, receives a data-in transfer.
// The OS readers provide it (IOCTL_SCSI_PASS_THROUGH, SG_IO); tests fake it.
type satTransport func(cdb, data []byte) (status byte, sense []byte, err error)

// satSession sends SAT commands through one transport, remembering which
// CDB length the device takes.
type satSession struct {
	send satTransport
	use  int // 16 or 12; 0 until known
}

// do sends c and returns its data (512 bytes for a data-in command) and
// the registers.
func (s *satSession) do(c satCommand) ([]byte, ataRegs, error) {
	var data []byte
	if c.DataIn {
		data = make([]byte, ataSectorSize)
	}
	lengths := []int{16, 12}
	if s.use != 0 {
		lengths = []int{s.use}
	}
	var lastErr error
	for _, n := range lengths {
		var cdb []byte
		if n == 16 {
			b, err := satCDB16(c)
			if err != nil {
				return nil, ataRegs{}, err
			}
			cdb = b[:]
		} else {
			b, err := satCDB12(c)
			if err != nil {
				return nil, ataRegs{}, err
			}
			cdb = b[:]
		}
		status, sense, err := s.send(cdb, data)
		if err != nil {
			return nil, ataRegs{}, err
		}
		regs, err := satCheck(c, status, sense)
		if errors.Is(err, errSATUnsupported) {
			lastErr = err
			continue
		}
		s.use = n
		return data, regs, err
	}
	return nil, ataRegs{}, lastErr
}

// ataReady reports whether an ATA status register looks like the drive's
// answer: DRDY set, BSY clear.
func ataReady(status byte) bool {
	return status&0x40 != 0 && status&0x80 == 0
}

// powerModeOfRegs reads CHECK POWER MODE's answer from the registers a
// drive returned; ok is false when they are not its answer (DRDY clear,
// or the seed handed back unchanged).
func powerModeOfRegs(r ataRegs) (mode byte, ok bool) {
	if !ataReady(r.Status) || r.Count == powerModeSeed {
		return 0, false
	}
	return r.Count, true
}

// errPowerUnknown: the drive's power mode could not be read and it may be
// a spinning disk, so nothing that could spin it up was sent.
var errPowerUnknown = errors.New("the power mode could not be read: the drive was not asked, as that could spin it up")

// satRead reads an ATA drive through SAT into h: its power mode first (a
// drive in standby is left asleep: asleep is returned and nothing else is
// sent), then IDENTIFY DEVICE, SMART READ DATA and THRESHOLDS, and RETURN
// STATUS. It returns an error, and leaves h as it was, if the device does
// not take ATA pass-through at all.
//
// If the power mode cannot be read (a bridge that returns no registers or
// its input), the drive is asked further only if mayWake: it does not
// rotate, or is known to be awake. Otherwise errPowerUnknown is returned
// and nothing else is sent.
func satRead(h *Health, send satTransport, mayWake bool) (asleep bool, err error) {
	s := &satSession{send: send}
	_, regs, err := s.do(satCheckPower)
	if errors.Is(err, errSATUnsupported) {
		return false, err
	}
	if mode, ok := powerModeOfRegs(regs); err == nil && ok {
		if ataStandby(mode) {
			return true, nil
		}
	} else if !mayWake {
		if err != nil {
			return false, errors.Join(errPowerUnknown, err)
		}
		return false, errPowerUnknown
	}
	// IDENTIFY decides whether SAT works at all.
	idb, _, err := s.do(satIdentify)
	if err != nil {
		return false, err
	}
	id, err := ParseATAIdentify(idb)
	if err != nil || id.Model == "" {
		return false, errSATUnsupported
	}
	h.Protocol = ProtocolATA
	if h.Firmware == "" {
		h.Firmware = id.Firmware
	}
	if h.Serial == "" {
		h.Serial = id.Serial
	}
	// The drive's own model, not the enclosure's (sysfs also cuts it to
	// 16 characters). Model stays the OS's: it names the drive in its ID
	// also while it is asleep.
	h.DriveModel = id.Model
	h.method("sat-identify")
	satSMART(h, s)
	return false, nil
}

// satSMART reads the SMART attributes and verdict once IDENTIFY worked;
// what fails is noted.
func satSMART(h *Health, s *satSession) {
	data, _, err := s.do(satSMARTData)
	if err != nil {
		h.note("SMART could not be read through ATA pass-through: " + err.Error())
		return
	}
	thresh, _, _ := s.do(satSMARTThresh)
	attrs, err := ParseATASMART(data, thresh)
	if err != nil {
		h.note("SMART data read through ATA pass-through: " + err.Error())
		return
	}
	if _, regs, err := s.do(satSMARTStatus); err == nil {
		if ok, err := smartStatusOf([8]byte{3: regs.LBAMid, 4: regs.LBAHigh, 6: regs.Status}); err == nil {
			h.SmartPassed = new(ok)
		}
	}
	applyATA(h, attrs, isSSDATA(attrs), true)
	h.method("sat-smart")
}
