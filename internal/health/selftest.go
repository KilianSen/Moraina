package health

import (
	"encoding/binary"
	"errors"
	"slices"
	"strconv"
)

// SMART self-tests: the drive's firmware tests itself in the background
// (a short test of a couple of minutes, or an extended one that reads the
// whole surface and can take hours) and keeps a log of the results. This
// file decodes the status and logs and builds the commands; the platform
// files send them (selftest_windows.go, selftest_linux.go), smartctl
// where there is no native way (selftest_smartctl.go), and SelfTester
// (selftest_run.go) decides which.
//
// Only the background ("off-line") modes are ever used: a captive test
// keeps the drive busy and unresponsive until it ends.

// SelfTestKind is a self-test to start, or the kind of one in the log.
type SelfTestKind string

// The self-tests. Abort stops the one running. Conveyance, Selective,
// Offline and Vendor appear only in logs.
const (
	SelfTestShort      SelfTestKind = "short"
	SelfTestExtended   SelfTestKind = "extended"
	SelfTestAbort      SelfTestKind = "abort"
	SelfTestConveyance SelfTestKind = "conveyance"
	SelfTestSelective  SelfTestKind = "selective"
	SelfTestOffline    SelfTestKind = "offline"
	SelfTestVendor     SelfTestKind = "vendor"
	SelfTestOther      SelfTestKind = "other"
)

// SelfTestResult is the outcome of a logged self-test.
type SelfTestResult string

// The outcomes.
const (
	ResultPassed      SelfTestResult = "passed"
	ResultFailed      SelfTestResult = "failed"
	ResultAborted     SelfTestResult = "aborted"
	ResultInterrupted SelfTestResult = "interrupted"
	ResultRunning     SelfTestResult = "running"
	ResultUnknown     SelfTestResult = "unknown"
)

// SelfTestEntry is one test in the drive's self-test log.
type SelfTestEntry struct {
	Kind   SelfTestKind   `json:"kind"`
	Result SelfTestResult `json:"result"`
	// Text is what the drive says about it, in words.
	Text string `json:"text"`
	// PowerOnHours is the drive's age when the test ran, if logged.
	PowerOnHours *int64 `json:"powerOnHours"`
	// At estimates when the test ran (Unix seconds) from PowerOnHours and
	// the drive's age now; 0 when that is not known. It assumes the
	// drive was powered on all the time since, so it is a lower bound of
	// how long ago.
	At int64 `json:"at"`
	// FailingLBA is the first sector that failed, if the drive says.
	FailingLBA *int64 `json:"failingLBA"`
	// Segment is the NVMe test segment that failed, 0 if none.
	Segment int `json:"segment"`
	// Remaining is the percent left of a test still running (ATA).
	Remaining int `json:"remaining"`
}

// SelfTestStatus is what a drive says about its self-tests.
type SelfTestStatus struct {
	Device   string   `json:"device"`
	Protocol Protocol `json:"protocol"`
	// Supported: the drive does self-tests. False also when it could not
	// be asked (see NeedsAdmin, Asleep, Notes).
	Supported bool `json:"supported"`
	// Known: the drive was asked and answered.
	Known bool `json:"known"`
	// Running: a test is under way; RunningKind is which and Progress
	// how far it got, in percent (-1 when the drive does not say).
	Running     bool         `json:"running"`
	RunningKind SelfTestKind `json:"runningKind"`
	Progress    int          `json:"progress"`
	// ShortMinutes and ExtendedMinutes are the drive's estimates of how
	// long each test takes, 0 when it gives none.
	ShortMinutes    int `json:"shortMinutes"`
	ExtendedMinutes int `json:"extendedMinutes"`
	// Log is the self-test log, most recent first.
	Log []SelfTestEntry `json:"log"`
	// PowerOnHours is the drive's age now, used to date the log.
	PowerOnHours *int64 `json:"powerOnHours"`

	// Elevated: Moraina runs as administrator (root), which starting a
	// test needs; NeedsAdmin: more could be done with those rights.
	Elevated   bool `json:"elevated"`
	NeedsAdmin bool `json:"needsAdmin"`
	// Asleep: the drive is in standby and was not woken to ask it;
	// starting a test wakes it.
	Asleep bool `json:"asleep"`
	// Via is how the drive was asked: "native" or "smartctl".
	Via string `json:"via"`
	// CanStart: a test can be started here (elevated, supported, a way
	// to send it). StartVia is how it would be sent.
	CanStart bool   `json:"canStart"`
	StartVia string `json:"startVia"`
	// SudoCommand is a terminal command that starts a short test as root,
	// offered where Moraina does not run as root and cannot restart so
	// (Linux, macOS); "" elsewhere.
	SudoCommand string `json:"sudoCommand"`
	// Notes say what could not be done and why.
	Notes []string `json:"notes"`
	// ReadAt is when this was read, Unix seconds.
	ReadAt int64 `json:"readAt"`
	// PowerUnknown: the drive's power mode could not be read and it showed
	// no I/O, so it was not asked (see powerUnknownStatus); starting a test
	// may wake it.
	PowerUnknown bool `json:"powerUnknown"`
}

func (s *SelfTestStatus) note(n string) {
	if !slices.Contains(s.Notes, n) {
		s.Notes = append(s.Notes, n)
	}
}

// Errors of self-test commands.
var (
	errSelfTestUnsupported = errors.New("no native way to run self-tests on this drive")
	errBadSelfTestKind     = errors.New("unknown self-test")
	errShortLog            = errors.New("short self-test log")
)

// ParseSelfTestKind validates a self-test asked for by name: only short,
// extended and abort are ever sent.
func ParseSelfTestKind(s string) (SelfTestKind, error) {
	if k := SelfTestKind(s); k == SelfTestShort || k == SelfTestExtended || k == SelfTestAbort {
		return k, nil
	}
	return "", errBadSelfTestKind
}

// --- ATA -----------------------------------------------------------------

// ATA SMART commands (ACS-3, 7.48): command B0h with the feature, LBA mid
// 4Fh and LBA high C2h.
const (
	ataSMARTReadData     = 0xD0
	ataSMARTExecOffline  = 0xD4
	ataSMARTReadLog      = 0xD5
	ataSMARTSignatureMid = 0x4F
	ataSMARTSignatureHi  = 0xC2
	ataLogSelfTest       = 0x06

	// EXECUTE OFF-LINE IMMEDIATE subcommands in LBA low (ACS-3 Table
	// 132): the off-line (background) modes. Captive modes (81h, 82h)
	// are never sent.
	ataSubShortOffline    = 0x01
	ataSubExtendedOffline = 0x02
	ataSubAbort           = 0x7F

	// SMART READ DATA offsets (ACS-3 Table 133).
	ataOffSelfTestStatus = 363
	ataOffOfflineCaps    = 367
	ataOffShortPoll      = 372
	ataOffExtendedPoll   = 373
	ataOffExtendedPollW  = 375
)

// ataSelfTestRegisters returns the features, sector count and LBA low,
// mid and high registers of SMART EXECUTE OFF-LINE IMMEDIATE for kind.
func ataSelfTestRegisters(kind SelfTestKind) ([5]byte, error) {
	var sub byte
	switch kind {
	case SelfTestShort:
		sub = ataSubShortOffline
	case SelfTestExtended:
		sub = ataSubExtendedOffline
	case SelfTestAbort:
		sub = ataSubAbort
	case SelfTestConveyance, SelfTestSelective, SelfTestOffline, SelfTestVendor, SelfTestOther:
		return [5]byte{}, errBadSelfTestKind
	default:
		return [5]byte{}, errBadSelfTestKind
	}
	return [5]byte{ataSMARTExecOffline, 0, sub, ataSMARTSignatureMid, ataSMARTSignatureHi}, nil
}

// ataReadLogRegisters returns the registers of SMART READ LOG for one
// sector of log.
func ataReadLogRegisters(log byte) [5]byte {
	return [5]byte{ataSMARTReadLog, 1, log, ataSMARTSignatureMid, ataSMARTSignatureHi}
}

// ataSMARTInfo is what SMART READ DATA says about self-tests.
type ataSMARTInfo struct {
	supported       bool
	status          byte
	shortMinutes    int
	extendedMinutes int
}

// parseATASelfTestData reads the self-test fields of SMART READ DATA.
func parseATASelfTestData(b []byte) (ataSMARTInfo, error) {
	if len(b) < ataSectorSize {
		return ataSMARTInfo{}, errShortATA
	}
	if !checksumOK(b[:ataSectorSize]) {
		return ataSMARTInfo{}, errATAChecksum
	}
	caps := b[ataOffOfflineCaps]
	info := ataSMARTInfo{
		// Bit 0: EXECUTE OFF-LINE IMMEDIATE; bit 4: short and extended
		// self-tests.
		supported:    caps&0x01 != 0 && caps&0x10 != 0,
		status:       b[ataOffSelfTestStatus],
		shortMinutes: int(b[ataOffShortPoll]),
	}
	info.extendedMinutes = int(b[ataOffExtendedPoll])
	if info.extendedMinutes == 0xFF {
		// Too long for a byte: the word at 375 has it.
		info.extendedMinutes = int(binary.LittleEndian.Uint16(b[ataOffExtendedPollW:]))
	}
	return info, nil
}

// ataExecStatus decodes a self-test execution status byte: the status in
// bits 7-4 and, while running, the percent remaining in tens in bits 3-0.
func ataExecStatus(v byte) (SelfTestResult, string, int) {
	remaining := int(v&0x0F) * 10
	switch v >> 4 {
	case 0:
		return ResultPassed, "Completed without error", 0
	case 1:
		return ResultAborted, "Aborted by the host", 0
	case 2:
		return ResultInterrupted, "Interrupted by a reset", 0
	case 3:
		return ResultFailed, "A fatal error kept the test from completing", 0
	case 4:
		return ResultFailed, "Failed (unknown element)", 0
	case 5:
		return ResultFailed, "Failed (electrical element)", 0
	case 6:
		return ResultFailed, "Failed (servo or seek element)", 0
	case 7:
		return ResultFailed, "Failed (read element)", 0
	case 8:
		return ResultFailed, "Failed (handling damage)", 0
	case 15:
		return ResultRunning, "In progress", min(remaining, 100)
	}
	return ResultUnknown, "Unknown status " + strconv.Itoa(int(v>>4)), 0
}

// ataTestKind names the test in an ATA self-test log entry (its LBA low
// register when it was started).
func ataTestKind(n byte) SelfTestKind {
	switch n {
	case 0x00:
		return SelfTestOffline
	case 0x01, 0x81:
		return SelfTestShort
	case 0x02, 0x82:
		return SelfTestExtended
	case 0x03, 0x83:
		return SelfTestConveyance
	case 0x04, 0x84:
		return SelfTestSelective
	}
	if n >= 0x40 && n <= 0x7E || n >= 0x90 {
		return SelfTestVendor
	}
	return SelfTestOther
}

// ATA SMART self-test log (log 06h, ACS-3 Table A.18): a 2-byte revision,
// 21 descriptors of 24 bytes from offset 2, vendor bytes, the index of the
// most recent descriptor (1-21, 0 when empty) at 508, a checksum at 511.
const (
	ataSelfTestEntries  = 21
	ataSelfTestEntrySz  = 24
	ataSelfTestIndexAt  = 508
	ataSelfTestLBAMask  = 0x0FFFFFFF
	ataSelfTestNoLBAAll = 0xFFFFFFFF
)

// parseATASelfTestLog decodes the SMART self-test log, most recent first.
func parseATASelfTestLog(b []byte) ([]SelfTestEntry, error) {
	if len(b) < ataSectorSize {
		return nil, errShortLog
	}
	if !checksumOK(b[:ataSectorSize]) {
		return nil, errATAChecksum
	}
	idx := int(b[ataSelfTestIndexAt])
	if idx > ataSelfTestEntries {
		idx = 0 // out of range: read the entries in order instead
	}
	out := []SelfTestEntry{}
	for n := range ataSelfTestEntries {
		// From the most recent backwards, wrapping around.
		i := n
		if idx > 0 {
			i = ((idx-1-n)%ataSelfTestEntries + ataSelfTestEntries) % ataSelfTestEntries
		}
		e := b[2+i*ataSelfTestEntrySz : 2+(i+1)*ataSelfTestEntrySz]
		if allZero(e[:9]) {
			continue
		}
		result, text, remaining := ataExecStatus(e[1])
		entry := SelfTestEntry{
			Kind: ataTestKind(e[0]), Result: result, Text: text, Remaining: remaining,
			PowerOnHours: new(int64(binary.LittleEndian.Uint16(e[2:]))),
		}
		if lba := binary.LittleEndian.Uint32(e[5:]); result == ResultFailed && lba != ataSelfTestNoLBAAll && lba&ataSelfTestLBAMask != ataSelfTestLBAMask {
			entry.FailingLBA = new(int64(lba & ataSelfTestLBAMask))
		}
		out = append(out, entry)
	}
	if idx == 0 {
		// No index: the order is unknown; the hours sort it.
		sortByHours(out)
	}
	return out, nil
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func sortByHours(es []SelfTestEntry) {
	for i := 1; i < len(es); i++ {
		for j := i; j > 0 && hours(es[j]) > hours(es[j-1]); j-- {
			es[j], es[j-1] = es[j-1], es[j]
		}
	}
}

func hours(e SelfTestEntry) int64 {
	if e.PowerOnHours == nil {
		return -1
	}
	return *e.PowerOnHours
}

// --- NVMe ----------------------------------------------------------------

// NVMe Device Self-test (NVM Express Base Specification 2.0, 5.11): admin
// opcode 14h, Self-test Code in CDW10 bits 3:0, the namespace FFFFFFFFh
// (all namespaces and the controller); and the Device Self-test log page
// (06h, Figure 211): current operation, its completion, then 20 result
// entries of 28 bytes.
const (
	nvmeAdminDeviceSelfTest = 0x14
	nvmeLogSelfTest         = 0x06
	nvmeSelfTestLogSize     = 4 + nvmeSelfTestEntries*nvmeSelfTestEntrySz
	nvmeSelfTestEntries     = 20
	nvmeSelfTestEntrySz     = 28
	nvmeNSIDAll             = 0xFFFFFFFF

	nvmeSTCShort    = 0x1
	nvmeSTCExtended = 0x2
	nvmeSTCAbort    = 0xF

	// Identify Controller: OACS (bit 4 Device Self-test) and EDSTT, the
	// extended test time in minutes.
	nvmeIdentOACS  = 256
	nvmeIdentEDSTT = 316
	// A short device self-test takes at most two minutes (5.11.1).
	nvmeShortMinutes = 2
)

// nvmeSelfTestCDW10 returns Device Self-test's CDW10 for kind.
func nvmeSelfTestCDW10(kind SelfTestKind) (uint32, error) {
	switch kind {
	case SelfTestShort:
		return nvmeSTCShort, nil
	case SelfTestExtended:
		return nvmeSTCExtended, nil
	case SelfTestAbort:
		return nvmeSTCAbort, nil
	case SelfTestConveyance, SelfTestSelective, SelfTestOffline, SelfTestVendor, SelfTestOther:
	}
	return 0, errBadSelfTestKind
}

// nvmeSelfTestLogCDW10 is Get Log Page's CDW10 for the self-test log:
// NUMDL (dwords - 1) in bits 16-31, the log ID in bits 0-7.
const nvmeSelfTestLogCDW10 = uint32(nvmeSelfTestLogSize/4-1)<<16 | nvmeLogSelfTest

// nvmeSelfTestCaps reads Identify Controller: whether Device Self-test is
// supported, and the extended test's time in minutes.
func nvmeSelfTestCaps(id []byte) (supported bool, extendedMinutes int, err error) {
	if len(id) < nvmeIdentEDSTT+2 {
		return false, 0, errShortNVMe
	}
	oacs := binary.LittleEndian.Uint16(id[nvmeIdentOACS:])
	return oacs&(1<<4) != 0, int(binary.LittleEndian.Uint16(id[nvmeIdentEDSTT:])), nil
}

// nvmeSelfTestLog is the decoded Device Self-test log.
type nvmeSelfTestLog struct {
	running  bool
	kind     SelfTestKind
	progress int
	entries  []SelfTestEntry
}

func nvmeTestKind(code byte) SelfTestKind {
	switch code {
	case nvmeSTCShort:
		return SelfTestShort
	case nvmeSTCExtended:
		return SelfTestExtended
	case 0xE:
		return SelfTestVendor
	}
	return SelfTestOther
}

// nvmeTestResult decodes a result entry's Self-test Result (Figure 212).
func nvmeTestResult(r byte) (SelfTestResult, string) {
	switch r {
	case 0x0:
		return ResultPassed, "Completed without error"
	case 0x1:
		return ResultAborted, "Aborted by a Device Self-test command"
	case 0x2:
		return ResultInterrupted, "Aborted by a controller reset"
	case 0x3:
		return ResultAborted, "Aborted: a namespace was removed"
	case 0x4:
		return ResultAborted, "Aborted by a format"
	case 0x5:
		return ResultFailed, "A fatal or unknown error kept the test from completing"
	case 0x6:
		return ResultFailed, "Failed (segment unknown)"
	case 0x7:
		return ResultFailed, "Failed in a test segment"
	case 0x8:
		return ResultAborted, "Aborted for an unknown reason"
	case 0x9:
		return ResultAborted, "Aborted by a sanitize"
	}
	return ResultUnknown, "Unknown result " + strconv.Itoa(int(r))
}

// parseNVMeSelfTestLog decodes the Device Self-test log page.
func parseNVMeSelfTestLog(b []byte) (nvmeSelfTestLog, error) {
	if len(b) < nvmeSelfTestLogSize {
		return nvmeSelfTestLog{}, errShortLog
	}
	l := nvmeSelfTestLog{progress: -1, entries: []SelfTestEntry{}}
	if op := b[0] & 0x0F; op != 0 {
		l.running = true
		l.kind = nvmeTestKind(op)
		l.progress = min(int(b[1]&0x7F), 100)
	}
	for i := range nvmeSelfTestEntries {
		e := b[4+i*nvmeSelfTestEntrySz : 4+(i+1)*nvmeSelfTestEntrySz]
		res := e[0] & 0x0F
		if res == 0xF {
			continue // entry not used
		}
		result, text := nvmeTestResult(res)
		entry := SelfTestEntry{Kind: nvmeTestKind(e[0] >> 4), Result: result, Text: text}
		if poh := binary.LittleEndian.Uint64(e[4:]); poh <= 1<<40 {
			entry.PowerOnHours = new(int64(poh))
		}
		if res == 0x7 {
			entry.Segment = int(e[1])
		}
		// Valid Diagnostic Information bit 1: the failing LBA is valid.
		if e[2]&0x02 != 0 && result == ResultFailed {
			if lba := binary.LittleEndian.Uint64(e[16:]); lba < 1<<62 {
				entry.FailingLBA = new(int64(lba))
			}
		}
		l.entries = append(l.entries, entry)
	}
	return l, nil
}

// dateLog dates each log entry from the drive's age now (powerOnHours) and
// the time now: a test logged at hour H ran about now - (age - H) hours
// ago, counting only powered-on time. wrap16: the log keeps the hours in
// 16 bits (ATA), so they are compared modulo 65536.
func dateLog(es []SelfTestEntry, powerOnHours *int64, now int64, wrap16 bool) {
	if powerOnHours == nil || *powerOnHours < 0 {
		return
	}
	cur := *powerOnHours
	for i := range es {
		e := &es[i]
		h := e.PowerOnHours
		if h == nil {
			continue
		}
		var ago int64
		switch {
		case wrap16:
			ago = ((cur-*h)%(1<<16) + 1<<16) % (1 << 16)
		case *h <= cur:
			ago = cur - *h
		default:
			continue // logged later than the drive's age: not datable
		}
		e.At = now - ago*3600
	}
}

// applyATASelfTestData fills st from SMART READ DATA: support, the polling
// times, the running test's progress, and the power-on hours (attribute
// 9) that date the log.
func applyATASelfTestData(st *SelfTestStatus, data []byte) error {
	info, err := parseATASelfTestData(data)
	if err != nil {
		return err
	}
	st.Protocol = ProtocolATA
	st.Known = true
	st.Supported = info.supported
	st.ShortMinutes, st.ExtendedMinutes = info.shortMinutes, info.extendedMinutes
	if r, _, remaining := ataExecStatus(info.status); r == ResultRunning {
		st.Running = true
		st.Progress = clampPercent(100 - remaining)
	}
	if attrs, err := ParseATASMART(data, nil); err == nil {
		for _, a := range attrs {
			if a.ID == 9 {
				st.PowerOnHours = new(a.Raw & low32)
			}
		}
	}
	return nil
}

// applyATASelfTestLog fills st's log from the SMART self-test log sector.
func applyATASelfTestLog(st *SelfTestStatus, b []byte) {
	es, err := parseATASelfTestLog(b)
	if err != nil {
		st.note("The self-test log could not be read: " + err.Error())
		return
	}
	st.Log = es
	if st.Running && len(es) > 0 && es[0].Result == ResultRunning {
		st.RunningKind = es[0].Kind
	}
}

// --- SCSI / ATA translation (Linux SG_IO) ----------------------------------

// ATA PASS-THROUGH (16) (SAT-4, 12.2.2): the CDB that carries an ATA
// command through a SCSI layer (libata, SAT bridges).
const (
	satPassThrough16  = 0x85
	satProtoPIODataIn = 4 // satProtoNonData and satCkCond: sat.go
	// Byte 2: CK_COND (return the registers), T_DIR from the device,
	// BYT_BLOK (count in blocks), T_LENGTH 2 (the count is in the sector
	// count field).
	satDirIn         = 1 << 3
	satBytBlok       = 1 << 2
	satLengthInCount = 2
)

// satCDB builds ATA PASS-THROUGH (16) for a 28-bit command with the given
// features, sector count, LBA low, mid and high registers (regs). dataIn
// reads regs[1] sectors (PIO data-in); otherwise there is no data, and
// ckCond asks for the registers back in the sense data.
func satCDB(command byte, regs [5]byte, dataIn, ckCond bool) [16]byte {
	var c [16]byte
	c[0] = satPassThrough16
	if dataIn {
		c[1] = satProtoPIODataIn << 1
		c[2] = satDirIn | satBytBlok | satLengthInCount
	} else {
		c[1] = satProtoNonData << 1
	}
	if ckCond {
		c[2] |= satCkCond
	}
	c[4] = regs[0]  // features (7:0)
	c[6] = regs[1]  // count (7:0)
	c[8] = regs[2]  // LBA low (7:0)
	c[10] = regs[3] // LBA mid (15:8)
	c[12] = regs[4] // LBA high (23:16)
	c[14] = command
	return c
}

// selfTestRegisters reads the ATA registers a CK_COND command returns in its
// sense data, as satRegisters does (fixed-format sense only with RECOVERED
// ERROR, ATA PASS-THROUGH INFORMATION AVAILABLE). It returns the sector
// count and status registers; ok is false when the sense has neither.
func selfTestRegisters(sense []byte) (count, status byte, ok bool) {
	r, err := satRegisters(sense)
	if err != nil {
		return 0, 0, false
	}
	return r.Count, r.Status, true
}

// powerModeOfSense reads CHECK POWER MODE's answer from the sense data it
// returned with CK_COND; ok is false when the sense holds no registers or
// they are not the drive's answer (see powerModeOfRegs).
func powerModeOfSense(sense []byte) (mode byte, ok bool) {
	r, err := satRegisters(sense)
	if err != nil {
		return 0, false
	}
	return powerModeOfRegs(r)
}

// selfTestPowerGate decides from CHECK POWER MODE's answer (mode, if
// known) whether a self-test query may read the drive: asleep when it is
// in standby; proceed false when the mode is not known and the drive may
// be a spinning disk not known to be awake (mayWake false), which a SMART
// read could spin up. Then nothing more is asked (see powerUnknownStatus).
func selfTestPowerGate(mode byte, known bool, mayWake func() bool) (asleep, proceed bool) {
	if known {
		return ataStandby(mode), !ataStandby(mode)
	}
	return false, mayWake()
}

// powerUnknownStatus is the native status of an ATA drive whose power mode
// could not be read and which may be a spinning disk not in use: it was
// not asked, as reading SMART could spin it up, and smartctl is not asked
// either (its -n standby relies on the same CHECK POWER MODE, see Read).
// A test can still be started once the user confirmed it may wake the
// drive (see SelfTester.Start).
func powerUnknownStatus(st SelfTestStatus) SelfTestStatus {
	st.Protocol = ProtocolATA
	st.PowerUnknown = true
	st.note("The drive's power mode could not be read, so its self-test status was not asked, as that could spin it up.")
	return st
}
