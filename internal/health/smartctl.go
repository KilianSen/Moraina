package health

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"moraina/internal/appenv"

	"moraina/internal/elevate"
)

// SmartctlTimeout bounds one smartctl run.
const SmartctlTimeout = 20 * time.Second

// smartctl's exit status is a bit mask (smartctl(8), EXIT STATUS).
const (
	ExitCommandLine  = 1 << 0 // the command line did not parse
	ExitOpenFailed   = 1 << 1 // the device could not be opened, or did not identify (or is asleep with -n)
	ExitCommandFail  = 1 << 2 // a SMART or other ATA command failed, or a checksum was wrong
	ExitDiskFailing  = 1 << 3 // SMART status: DISK FAILING
	ExitPrefail      = 1 << 4 // a pre-fail attribute is at or below its threshold
	ExitPastPrefail  = 1 << 5 // an attribute was at or below its threshold in the past
	ExitErrorLog     = 1 << 6 // the device error log has entries
	ExitSelfTestErrs = 1 << 7 // the self-test log has errors
)

// SmartctlFatal reports whether an exit status means there is no data to
// read: only the command line and open failures are; the other bits
// describe the drive.
func SmartctlFatal(code int) bool { return code&(ExitCommandLine|ExitOpenFailed) != 0 }

// FindSmartctl returns the smartctl to use, "" if none is installed.
//
// Moraina may run as administrator (root), and then runs this smartctl
// with those rights: it must not come from a folder a user can write to.
// On Windows only smartmontools' own folders below Program Files are
// looked in (found through the known-folder API, not the environment,
// which the user controls), never PATH: a user-writable PATH folder such
// as %LOCALAPPDATA%\Microsoft\WindowsApps could hold a planted
// smartctl.exe. On Linux and macOS, root looks only in fixed system folders
// and takes a smartctl only if it and its folder are owned by root and
// writable by no one else; an ordinary user may use PATH (which a GUI app
// often lacks the sbin folders of), then the same folders.
func FindSmartctl() string {
	return findSmartctl(elevate.IsElevated(), exec.LookPath, smartctlCandidates(), smartctlTrusted)
}

// findSmartctl is FindSmartctl with its dependencies given: whether
// running elevated, PATH lookup, the fixed candidates and the check a
// candidate must pass when elevated.
func findSmartctl(elevated bool, lookPath func(string) (string, error), candidates []string, trusted func(string) bool) string {
	if !elevated && runtime.GOOS != "windows" {
		if p, err := lookPath("smartctl"); err == nil {
			if abs, err := filepath.Abs(p); err == nil {
				return abs
			}
			return p
		}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err != nil || st.IsDir() {
			continue
		}
		if elevated && !trusted(c) {
			continue
		}
		return c
	}
	return ""
}

// RefusedSmartctl returns the smartctl FindSmartctl passed over because
// Moraina runs elevated and the file or its folder is not root's alone
// (Homebrew's /opt/homebrew/sbin belongs to the user who installed it), if
// FindSmartctl found none it could use; "" otherwise.
func RefusedSmartctl() string {
	return refusedSmartctl(elevate.IsElevated(), smartctlCandidates(), smartctlTrusted)
}

func refusedSmartctl(elevated bool, candidates []string, trusted func(string) bool) string {
	if !elevated {
		return ""
	}
	refused := ""
	for _, c := range candidates {
		if st, err := os.Stat(c); err != nil || st.IsDir() {
			continue
		}
		if trusted(c) {
			return "" // FindSmartctl uses this one
		}
		if refused == "" {
			refused = c
		}
	}
	return refused
}

// rootOnlyWritable reports whether a file or folder with this owner and
// mode can be changed by root alone: owned by root (uid 0) and writable by
// neither its group nor others.
func rootOnlyWritable(uid uint32, mode os.FileMode) bool {
	return uid == 0 && mode.Perm()&0o022 == 0
}

// SmartctlDevice returns the device name smartctl takes for an OS device:
// /dev/pdN for \\.\PhysicalDriveN on Windows (smartctl's own name for
// physical drives, which also finds NVMe drives), /dev/diskN on macOS, the
// device itself on Linux. "" when there is none.
func SmartctlDevice(goos, device string) string {
	switch goos {
	case "windows":
		const prefix = `\\.\physicaldrive`
		if strings.HasPrefix(strings.ToLower(device), prefix) {
			if n, err := strconv.Atoi(device[len(prefix):]); err == nil && n >= 0 {
				return "/dev/pd" + strconv.Itoa(n)
			}
		}
		return ""
	case "darwin":
		d := strings.TrimPrefix(device, "/dev/")
		if strings.HasPrefix(d, "disk") {
			return "/dev/" + d
		}
		return ""
	default:
		if strings.HasPrefix(device, "/dev/") {
			return device
		}
		return ""
	}
}

// smartctlWaitDelay is how long a stopped smartctl may take to end and let
// go of its output before it is abandoned.
const smartctlWaitDelay = 2 * time.Second

// RunSmartctl runs smartctl -j -a on dev and parses what it says. -n
// standby keeps a sleeping hard disk asleep. The returned Health has
// Source "smartctl" if smartctl gave data.
//
// It returns within SmartctlTimeout plus a few seconds whatever smartctl
// does: at the deadline smartctl is killed (on Unix with its process
// group); one stuck in uninterruptible I/O (a dying disk, a hung USB
// bridge) ends only when the OS lets go, and is left behind rather than
// waited for.
func RunSmartctl(ctx context.Context, smartctl, dev string) (Health, error) {
	return RunSmartctlType(ctx, smartctl, dev, "")
}

// RunSmartctlType is RunSmartctl with smartctl's device type (-d), for a
// drive behind a USB bridge smartctl does not recognize on its own (see
// Bridge.SmartctlType); "" lets smartctl pick.
func RunSmartctlType(ctx context.Context, smartctl, dev, devType string) (Health, error) {
	ctx, cancel := context.WithTimeout(ctx, SmartctlTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, smartctl, smartctlArgs(dev, devType)...) //nolint:gosec // G204: smartctl found by FindSmartctl; the device and type are single arguments, never parsed by a shell
	hideWindow(cmd)
	ownProcessGroup(cmd)
	cmd.Env = appenv.ForChild() // not an AppImage's library paths
	// Once killed, Wait gives up on output still held open (by a child of
	// smartctl's) after this long.
	cmd.WaitDelay = smartctlWaitDelay
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Start(); err != nil {
		return Health{}, err
	}
	ok, err := waitAbandonable(ctx, cmd.Wait, smartctlWaitDelay+time.Second)
	if !ok {
		return Health{}, errors.New("smartctl did not answer in time and could not be stopped")
	}
	code := 0
	var exitErr *exec.ExitError
	switch {
	case ctx.Err() != nil && err != nil:
		return Health{}, errors.New("smartctl did not answer in time")
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	case err != nil:
		return Health{}, err
	}
	return ParseSmartctl(stdout.Bytes(), code)
}

// smartctlTypes are the device types smartctlArgs passes on: the only
// ones Bridge.SmartctlType names.
var smartctlTypes = map[string]bool{"sat": true, "sntjmicron": true, "sntrealtek": true, "sntasmedia": true}

// smartctlArgs are smartctl's arguments for reading dev: -d devType only
// for a known read-only type.
func smartctlArgs(dev, devType string) []string {
	args := []string{"-j", "-a", "-n", "standby"}
	if smartctlTypes[devType] {
		args = append(args, "-d", devType)
	}
	return append(args, dev)
}

// waitAbandonable calls wait in a goroutine and returns true and its
// result, unless ctx ends and wait has not returned grace later: then it
// returns false and leaves the goroutine behind.
func waitAbandonable(ctx context.Context, wait func() error, grace time.Duration) (bool, error) {
	done := make(chan error, 1)
	go func() { done <- wait() }()
	select {
	case err := <-done:
		return true, err
	case <-ctx.Done():
	}
	t := time.NewTimer(grace)
	defer t.Stop()
	select {
	case err := <-done:
		return true, err
	case <-t.C:
		return false, nil
	}
}

// smartctlJSON is the part of smartctl's JSON output read here.
type smartctlJSON struct {
	Smartctl struct {
		ExitStatus *int `json:"exit_status"`
		Messages   []struct {
			String   string `json:"string"`
			Severity string `json:"severity"`
		} `json:"messages"`
	} `json:"smartctl"`
	Device struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Protocol string `json:"protocol"`
	} `json:"device"`
	ModelName       string `json:"model_name"`
	ModelFamily     string `json:"model_family"`
	SerialNumber    string `json:"serial_number"`
	FirmwareVersion string `json:"firmware_version"`
	UserCapacity    struct {
		Bytes json.Number `json:"bytes"`
	} `json:"user_capacity"`
	RotationRate     *int `json:"rotation_rate"`
	LogicalBlockSize *int `json:"logical_block_size"`
	SmartStatus      *struct {
		Passed *bool `json:"passed"`
	} `json:"smart_status"`
	Temperature struct {
		Current          *int `json:"current"`
		OpLimitMax       *int `json:"op_limit_max"`
		CriticalLimitMax *int `json:"critical_limit_max"`
	} `json:"temperature"`
	PowerOnTime struct {
		Hours *json.Number `json:"hours"`
	} `json:"power_on_time"`
	PowerCycleCount *json.Number `json:"power_cycle_count"`
	NVMeTempThresh  struct {
		Warning  *int `json:"warning"`
		Critical *int `json:"critical"`
	} `json:"nvme_composite_temperature_threshold"`
	NVMeLog        *smartctlNVMeLog  `json:"nvme_smart_health_information_log"`
	ATAAttributes  *smartctlATATable `json:"ata_smart_attributes"`
	ATADeviceStats *struct {
		Pages []smartctlDevStatPage `json:"pages"`
	} `json:"ata_device_statistics"`
	SCSIGrownDefects *json.Number `json:"scsi_grown_defect_list"`
}

// ParseSmartctl reads smartctl's JSON output (smartctl -j -a) given its
// exit status. The exit status is a bit mask: a failing disk or entries in
// the error log are reported alongside the data, which is parsed all the
// same; only when smartctl could not open the device (or the disk is
// asleep, with -n standby) is there an error and no data.
func ParseSmartctl(out []byte, exitCode int) (Health, error) {
	h := Health{Protocol: ProtocolUnknown}
	var j smartctlJSON
	if err := json.Unmarshal(out, &j); err != nil {
		if exitCode != 0 {
			return h, errors.New("smartctl failed with status " + strconv.Itoa(exitCode))
		}
		return h, errors.New("smartctl's output was not JSON: is it older than 7.0?")
	}
	if j.Smartctl.ExitStatus != nil && exitCode == 0 {
		exitCode = *j.Smartctl.ExitStatus
	}
	msgs := make([]string, 0, len(j.Smartctl.Messages))
	for _, m := range j.Smartctl.Messages {
		msgs = append(msgs, m.String)
	}
	msg := strings.Join(msgs, "; ")
	if SmartctlFatal(exitCode) {
		return smartctlFailure(msg, exitCode)
	}

	switch strings.ToLower(j.Device.Protocol) {
	case "nvme":
		h.Protocol = ProtocolNVMe
	case "ata":
		h.Protocol = ProtocolATA
	case "scsi":
		h.Protocol = ProtocolSCSI
	}
	h.Model = cleanString(j.ModelName)
	h.Serial = cleanString(j.SerialNumber)
	h.Firmware = cleanString(j.FirmwareVersion)
	if n, ok := num(j.UserCapacity.Bytes); ok {
		h.Capacity = n
	}
	if j.SmartStatus != nil && j.SmartStatus.Passed != nil {
		h.SmartPassed = new(*j.SmartStatus.Passed)
	}
	if exitCode&ExitDiskFailing != 0 {
		h.SmartPassed = new(false)
	}
	h.Temperature = j.Temperature.Current
	h.TempWarning = firstInt(j.NVMeTempThresh.Warning, j.Temperature.OpLimitMax)
	h.TempCritical = firstInt(j.NVMeTempThresh.Critical, j.Temperature.CriticalLimitMax)
	if j.PowerOnTime.Hours != nil {
		h.PowerOnHours = numPtr(*j.PowerOnTime.Hours)
	}
	if j.PowerCycleCount != nil {
		h.PowerCycles = numPtr(*j.PowerCycleCount)
	}
	if j.NVMeLog != nil {
		applySmartctlNVMe(&h, j.NVMeLog)
	}
	if j.ATADeviceStats != nil {
		sector := 512
		if j.LogicalBlockSize != nil && *j.LogicalBlockSize > 0 {
			sector = *j.LogicalBlockSize // 4096 on 4Kn drives
		}
		applySmartctlDevStats(&h, j.ATADeviceStats.Pages, int64(sector))
	}
	if j.ATAAttributes != nil {
		attrs := smartctlAttributes(j.ATAAttributes)
		// Rotation rate 0 is "solid state"; older disks and some USB
		// bridges report none, so then the attributes decide, as natively.
		ssd := j.RotationRate != nil && *j.RotationRate == 0 || j.RotationRate == nil && isSSDATA(attrs)
		applyATA(&h, attrs, ssd, false)
	}
	if j.SCSIGrownDefects != nil && h.Reallocated == nil {
		h.Reallocated = numPtr(*j.SCSIGrownDefects)
	}
	if h.Protocol == ProtocolUnknown && len(h.Attributes) > 0 {
		h.Protocol = ProtocolATA
	}
	if note := smartctlNote(msgs); exitCode&ExitCommandFail != 0 && note != "" {
		h.note("smartctl: " + note)
	}
	if h.HasData() {
		h.Source = SourceSmartctl
		h.method("smartctl")
	}
	return h, nil
}

// smartctlNote joins smartctl's messages into a note, leaving out those
// that say nothing about the drive.
func smartctlNote(msgs []string) string {
	notes := slices.DeleteFunc(slices.Clone(msgs), func(m string) bool { return harmlessSmartctlMessage(runtime.GOOS, m) })
	return strings.Join(notes, "; ")
}

// harmlessSmartctlMessage reports whether smartctl's message m, on the OS
// goos, is a known failure that says nothing about the drive. On macOS the
// NVMe Error Information log is not passed through (Apple's NVMe driver
// answers GetLogPage for it with an error, smartctl prints "Read 1 entries
// from Error Information Log failed: GetLogPage failed: system=0x38,
// sub=0x0, code=745" and sets exit bit 2): the SMART / Health log, which
// holds the error count, is read all the same.
func harmlessSmartctlMessage(goos, m string) bool {
	return goos == "darwin" && strings.HasPrefix(m, "Read ") &&
		strings.Contains(m, " entries from Error Information Log failed: GetLogPage failed")
}

// smartctlFailure explains a fatal exit status from smartctl's messages.
func smartctlFailure(msg string, exitCode int) (Health, error) {
	h := Health{Protocol: ProtocolUnknown}
	lower := strings.ToLower(msg)
	has := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(lower, p) })
	}
	switch {
	case has("standby", "sleep"):
		h.Asleep = true
		return h, ErrAsleep
	case has("permission denied", "access is denied", "operation not permitted", "administrator", "must be root"):
		h.NeedsAdmin = true
		return h, errNeedsAdmin
	}
	if msg == "" {
		msg = "smartctl could not read the device (status " + strconv.Itoa(exitCode) + ")"
	}
	return h, errors.New(msg)
}

// applySmartctlNVMe takes the NVMe SMART / Health log smartctl read.
func applySmartctlNVMe(h *Health, l *smartctlNVMeLog) {
	h.Protocol = ProtocolNVMe
	h.CriticalWarning = l.CriticalWarning
	if h.Temperature == nil {
		h.Temperature = l.Temperature
	}
	h.AvailableSpare = l.AvailableSpare
	h.AvailableSpareThreshold = l.SpareThreshold
	if l.PercentageUsed != nil {
		h.PercentUsed = l.PercentageUsed
		h.WearSource = "nvme"
	}
	if n, ok := num(l.DataUnitsRead); ok {
		h.DataRead = new(dataUnits(uint64(n)))
	}
	if n, ok := num(l.DataUnitsWrite); ok {
		h.DataWritten = new(dataUnits(uint64(n)))
	}
	h.PowerCycles = orNum(h.PowerCycles, l.PowerCycles)
	h.PowerOnHours = orNum(h.PowerOnHours, l.PowerOnHours)
	h.UnsafeShutdowns = numPtr(l.UnsafeShutdowns)
	h.MediaErrors = numPtr(l.MediaErrors)
	h.ErrorLogEntries = numPtr(l.ErrLogEntries)
	if cw := l.CriticalWarning; cw != nil && (h.SmartPassed == nil || (*cw != 0 && nvmePassed(*cw))) {
		// smartctl fails an NVMe drive on any critical warning bit, the
		// temperature bit too; that one is a temperature warning here.
		h.SmartPassed = new(nvmePassed(*l.CriticalWarning))
	}
}

// smartctlAttributes converts smartctl's attribute table.
func smartctlAttributes(t *smartctlATATable) []Attribute {
	attrs := make([]Attribute, 0, len(t.Table))
	for _, r := range t.Table {
		raw, _ := num(r.Raw.Value)
		attrs = append(attrs, Attribute{
			ID: r.ID, Name: r.Name, Value: r.Value, Worst: r.Worst, Thresh: r.Thresh,
			Raw: raw, RawString: r.Raw.String, Failing: r.WhenFailed == "now",
		})
	}
	return attrs
}

// applySmartctlDevStats takes the Device Statistics smartctl read (it
// knows the pages; the offsets are the same as in the log). The logical
// sectors written and read are counted in sector bytes.
func applySmartctlDevStats(h *Health, pages []smartctlDevStatPage, sector int64) {
	for _, p := range pages {
		for _, e := range p.Table {
			if e.Value == nil || !e.Flags.Valid {
				continue
			}
			v, ok := num(*e.Value)
			if !ok && p.Number != devStatTemperature {
				continue
			}
			switch {
			case p.Number == devStatSolidState && e.Offset == 8 && h.PercentUsed == nil:
				h.PercentUsed = new(int(v))
				h.WearSource = "ata:device-statistics"
			case p.Number == devStatGeneral && e.Offset == 24 && h.DataWritten == nil:
				h.DataWritten = new(v * sector)
			case p.Number == devStatGeneral && e.Offset == 40 && h.DataRead == nil:
				h.DataRead = new(v * sector)
			case p.Number == devStatErrors && e.Offset == 8 && h.ReportedUncorrectable == nil:
				h.ReportedUncorrectable = new(v)
			}
		}
	}
}

// smartctlNVMeLog is nvme_smart_health_information_log.
type smartctlNVMeLog struct {
	CriticalWarning *int        `json:"critical_warning"`
	Temperature     *int        `json:"temperature"`
	AvailableSpare  *int        `json:"available_spare"`
	SpareThreshold  *int        `json:"available_spare_threshold"`
	PercentageUsed  *int        `json:"percentage_used"`
	DataUnitsRead   json.Number `json:"data_units_read"`
	DataUnitsWrite  json.Number `json:"data_units_written"`
	PowerCycles     json.Number `json:"power_cycles"`
	PowerOnHours    json.Number `json:"power_on_hours"`
	UnsafeShutdowns json.Number `json:"unsafe_shutdowns"`
	MediaErrors     json.Number `json:"media_errors"`
	ErrLogEntries   json.Number `json:"num_err_log_entries"`
}

// smartctlATATable is ata_smart_attributes.
type smartctlATATable struct {
	Table []struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Value  int    `json:"value"`
		Worst  int    `json:"worst"`
		Thresh int    `json:"thresh"`
		// WhenFailed is "now", "past" or "".
		WhenFailed string `json:"when_failed"`
		Raw        struct {
			Value  json.Number `json:"value"`
			String string      `json:"string"`
		} `json:"raw"`
	} `json:"table"`
}

// smartctlDevStatPage is a page of ata_device_statistics.
type smartctlDevStatPage struct {
	Number int `json:"number"`
	Table  []struct {
		Offset int          `json:"offset"`
		Value  *json.Number `json:"value"`
		Flags  struct {
			Valid bool `json:"valid"`
		} `json:"flags"`
	} `json:"table"`
}

// ErrAsleep is returned when smartctl left a disk in standby.
var ErrAsleep = errors.New("the disk is asleep (standby): it was not woken to read it")

// num reads a JSON number as a non-negative int64, saturating.
func num(n json.Number) (int64, bool) {
	if n == "" {
		return 0, false
	}
	if i, err := n.Int64(); err == nil {
		return max(i, 0), true
	}
	if f, err := n.Float64(); err == nil {
		if f >= math.MaxInt64 {
			return math.MaxInt64, true
		}
		return max(int64(f), 0), true
	}
	return 0, false
}

func numPtr(n json.Number) *int64 {
	if v, ok := num(n); ok {
		return new(v)
	}
	return nil
}

func orNum(cur *int64, n json.Number) *int64 {
	if cur != nil {
		return cur
	}
	return numPtr(n)
}

func firstInt(vs ...*int) *int {
	for _, v := range vs {
		if v != nil && *v > 0 {
			return new(*v)
		}
	}
	return nil
}
