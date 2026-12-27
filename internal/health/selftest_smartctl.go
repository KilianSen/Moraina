package health

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"moraina/internal/appenv"
)

// Self-tests through smartctl: the only way on macOS, and the fallback
// where the native commands are not available (NVMe on Windows, drives
// behind bridges the native path does not reach).

// smartctlSelfTestTimeout bounds one smartctl self-test command: starting
// a test returns at once (the drive runs it in the background).
const smartctlSelfTestTimeout = SmartctlTimeout

// smartctlStatusArgs are the arguments that read the self-test status and
// log: capabilities (-c, with the running test's status and the polling
// times), the attributes or health log (-A, for the power-on hours that
// date the log) and the self-test log, leaving a sleeping disk asleep.
func smartctlStatusArgs(dev string) []string {
	return []string{"-j", "-c", "-A", "-l", "selftest", "-n", "standby", dev}
}

// smartctlStartArgs are the arguments that start (or abort) a test. A
// test is started in smartctl's default off-line mode, never captive (-C).
// Unless wake, -n standby has smartctl leave a sleeping disk alone.
func smartctlStartArgs(kind SelfTestKind, dev string, wake bool) ([]string, error) {
	args := []string{"-j"}
	if !wake {
		args = append(args, "-n", "standby")
	}
	switch kind {
	case SelfTestShort:
		args = append(args, "-t", "short")
	case SelfTestExtended:
		args = append(args, "-t", "long")
	case SelfTestAbort:
		args = append(args, "-X")
	default:
		return nil, errBadSelfTestKind
	}
	return append(args, dev), nil
}

// runSmartctlArgs runs smartctl with args the way RunSmartctl does (no
// console window, its own process group killed at the deadline, the
// environment for children, abandoned if it cannot be stopped) and returns
// its output and exit status.
func runSmartctlArgs(ctx context.Context, smartctl string, args []string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, smartctlSelfTestTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, smartctl, args...) //nolint:gosec // G204: smartctl found by FindSmartctl; fixed arguments and a device from discovery, never parsed by a shell
	hideWindow(cmd)
	ownProcessGroup(cmd)
	cmd.Env = appenv.ForChild()
	cmd.WaitDelay = smartctlWaitDelay
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Start(); err != nil {
		return nil, 0, err
	}
	ok, err := waitAbandonable(ctx, cmd.Wait, smartctlWaitDelay+time.Second)
	if !ok {
		return nil, 0, errors.New("smartctl did not answer in time and could not be stopped")
	}
	var exitErr *exec.ExitError
	switch {
	case ctx.Err() != nil && err != nil:
		return nil, 0, errors.New("smartctl did not answer in time")
	case errors.As(err, &exitErr):
		return stdout.Bytes(), exitErr.ExitCode(), nil
	case err != nil:
		return nil, 0, err
	}
	return stdout.Bytes(), 0, nil
}

// smartctlSelfTestJSON is the part of smartctl's JSON read for self-tests.
type smartctlSelfTestJSON struct {
	Smartctl struct {
		ExitStatus *int `json:"exit_status"`
		Messages   []struct {
			String string `json:"string"`
		} `json:"messages"`
	} `json:"smartctl"`
	Device struct {
		Protocol string `json:"protocol"`
	} `json:"device"`
	PowerOnTime struct {
		Hours *json.Number `json:"hours"`
	} `json:"power_on_time"`
	ATASmartData *struct {
		SelfTest *struct {
			Status *smartctlTestStatus `json:"status"`
			// PollingMinutes: the drive's estimates.
			PollingMinutes struct {
				Short    *int `json:"short"`
				Extended *int `json:"extended"`
			} `json:"polling_minutes"`
		} `json:"self_test"`
		Capabilities *struct {
			SelfTestsSupported *bool `json:"self_tests_supported"`
		} `json:"capabilities"`
	} `json:"ata_smart_data"`
	ATASelfTestLog *struct {
		Standard *struct {
			Table []struct {
				Type struct {
					Value  int    `json:"value"`
					String string `json:"string"`
				} `json:"type"`
				Status        smartctlTestStatus `json:"status"`
				LifetimeHours *json.Number       `json:"lifetime_hours"`
				LBA           *json.Number       `json:"lba"`
			} `json:"table"`
		} `json:"standard"`
	} `json:"ata_smart_self_test_log"`
	NVMeOptionalAdmin *struct {
		SelfTest *bool `json:"self_test"`
	} `json:"nvme_optional_admin_commands"`
	NVMeSelfTestLog *struct {
		Current struct {
			Value  int    `json:"value"`
			String string `json:"string"`
		} `json:"current_self_test_operation"`
		CompletionPercent *int `json:"current_self_test_completion_percent"`
		Table             []struct {
			Code struct {
				Value int `json:"value"`
			} `json:"self_test_code"`
			Result struct {
				Value  int    `json:"value"`
				String string `json:"string"`
			} `json:"self_test_result"`
			PowerOnHours *json.Number `json:"power_on_hours"`
			LBA          *json.Number `json:"lba"`
			Segment      *int         `json:"segment"`
		} `json:"table"`
	} `json:"nvme_self_test_log"`
}

// smartctlTestStatus is an ATA self-test status as smartctl gives it: the
// execution status byte and its meaning.
type smartctlTestStatus struct {
	Value            int    `json:"value"`
	String           string `json:"string"`
	RemainingPercent *int   `json:"remaining_percent"`
}

// parseSmartctlSelfTest reads smartctl's JSON (smartctlStatusArgs) given
// its exit status. Bit 7 of the status (errors in the self-test log)
// describes the drive and is not a failure to read.
func parseSmartctlSelfTest(out []byte, exitCode int, now int64) (SelfTestStatus, error) {
	st := SelfTestStatus{Protocol: ProtocolUnknown, Progress: -1, Log: []SelfTestEntry{}, Via: "smartctl"}
	var j smartctlSelfTestJSON
	if err := json.Unmarshal(out, &j); err != nil {
		if exitCode != 0 {
			return st, errors.New("smartctl failed with status " + strconv.Itoa(exitCode))
		}
		return st, errors.New("smartctl's output was not JSON: is it older than 7.0?")
	}
	if j.Smartctl.ExitStatus != nil && exitCode == 0 {
		exitCode = *j.Smartctl.ExitStatus
	}
	if SmartctlFatal(exitCode) {
		_, err := smartctlFailure(smartctlMessages(j.Smartctl.Messages), exitCode)
		if errors.Is(err, ErrAsleep) {
			st.Asleep = true
		}
		return st, err
	}
	switch strings.ToLower(j.Device.Protocol) {
	case "ata":
		st.Protocol = ProtocolATA
	case "nvme":
		st.Protocol = ProtocolNVMe
	case "scsi":
		st.Protocol = ProtocolSCSI
	}
	if j.PowerOnTime.Hours != nil {
		st.PowerOnHours = numPtr(*j.PowerOnTime.Hours)
	}
	wrap16 := false
	switch {
	case j.ATASmartData != nil:
		wrap16 = true
		st.Protocol = ProtocolATA
		st.Known = true
		applySmartctlATASelfTest(&st, &j)
	case j.NVMeSelfTestLog != nil || j.NVMeOptionalAdmin != nil:
		st.Protocol = ProtocolNVMe
		st.Known = true
		applySmartctlNVMeSelfTest(&st, &j)
	}
	dateLog(st.Log, st.PowerOnHours, now, wrap16)
	return st, nil
}

func smartctlMessages(ms []struct {
	String string `json:"string"`
},
) string {
	parts := make([]string, 0, len(ms))
	for _, m := range ms {
		parts = append(parts, m.String)
	}
	return strings.Join(parts, "; ")
}

func applySmartctlATASelfTest(st *SelfTestStatus, j *smartctlSelfTestJSON) {
	d := j.ATASmartData
	if d.Capabilities != nil && d.Capabilities.SelfTestsSupported != nil {
		st.Supported = *d.Capabilities.SelfTestsSupported
	}
	if t := d.SelfTest; t != nil {
		if t.PollingMinutes.Short != nil {
			st.ShortMinutes = max(*t.PollingMinutes.Short, 0)
		}
		if t.PollingMinutes.Extended != nil {
			st.ExtendedMinutes = max(*t.PollingMinutes.Extended, 0)
		}
		if t.Status != nil && t.Status.Value >= 0 && t.Status.Value <= 0xFF {
			if r, _, remaining := ataExecStatus(byte(t.Status.Value)); r == ResultRunning {
				st.Running = true
				if t.Status.RemainingPercent != nil {
					remaining = *t.Status.RemainingPercent
				}
				st.Progress = clampPercent(100 - remaining)
			}
		}
	}
	applySmartctlATALog(st, j)
}

// applySmartctlATALog takes the self-test log smartctl read.
func applySmartctlATALog(st *SelfTestStatus, j *smartctlSelfTestJSON) {
	if j.ATASelfTestLog == nil || j.ATASelfTestLog.Standard == nil {
		return
	}
	for _, r := range j.ATASelfTestLog.Standard.Table {
		if r.Status.Value < 0 || r.Status.Value > 0xFF || r.Type.Value < 0 || r.Type.Value > 0xFF {
			continue
		}
		result, text, remaining := ataExecStatus(byte(r.Status.Value))
		e := SelfTestEntry{Kind: ataTestKind(byte(r.Type.Value)), Result: result, Text: text, Remaining: remaining}
		if r.LifetimeHours != nil {
			e.PowerOnHours = numPtr(*r.LifetimeHours)
		}
		if r.LBA != nil && result == ResultFailed {
			e.FailingLBA = numPtr(*r.LBA)
		}
		st.Log = append(st.Log, e)
		if result == ResultRunning && !st.Running {
			st.Running, st.RunningKind = true, e.Kind
			st.Progress = clampPercent(100 - remaining)
		}
	}
	if st.Running && st.RunningKind == "" && len(st.Log) > 0 && st.Log[0].Result == ResultRunning {
		st.RunningKind = st.Log[0].Kind
	}
}

func applySmartctlNVMeSelfTest(st *SelfTestStatus, j *smartctlSelfTestJSON) {
	if j.NVMeOptionalAdmin != nil && j.NVMeOptionalAdmin.SelfTest != nil {
		st.Supported = *j.NVMeOptionalAdmin.SelfTest
	} else if j.NVMeSelfTestLog != nil {
		st.Supported = true // a drive without self-tests has no log
	}
	st.ShortMinutes = nvmeShortMinutes
	l := j.NVMeSelfTestLog
	if l == nil {
		return
	}
	if op := l.Current.Value; op > 0 && op <= 0xF {
		st.Running = true
		st.RunningKind = nvmeTestKind(byte(op))
		if l.CompletionPercent != nil {
			st.Progress = clampPercent(*l.CompletionPercent)
		}
	}
	for _, r := range l.Table {
		if r.Result.Value < 0 || r.Result.Value >= 0xF || r.Code.Value < 0 || r.Code.Value > 0xF {
			continue
		}
		result, text := nvmeTestResult(byte(r.Result.Value))
		e := SelfTestEntry{Kind: nvmeTestKind(byte(r.Code.Value)), Result: result, Text: text}
		if r.PowerOnHours != nil {
			e.PowerOnHours = numPtr(*r.PowerOnHours)
		}
		if r.LBA != nil && result == ResultFailed {
			e.FailingLBA = numPtr(*r.LBA)
		}
		if r.Segment != nil && r.Result.Value == 0x7 {
			e.Segment = max(*r.Segment, 0)
		}
		st.Log = append(st.Log, e)
	}
}

// parseSmartctlStart reads what smartctl said to a start or abort: an
// error when it could not open the drive, left it asleep or the drive
// refused.
func parseSmartctlStart(out []byte, exitCode int) error {
	var j smartctlSelfTestJSON
	msg := ""
	if err := json.Unmarshal(out, &j); err == nil {
		if j.Smartctl.ExitStatus != nil && exitCode == 0 {
			exitCode = *j.Smartctl.ExitStatus
		}
		msg = smartctlMessages(j.Smartctl.Messages)
	}
	if SmartctlFatal(exitCode) {
		_, err := smartctlFailure(msg, exitCode)
		return err
	}
	if exitCode&ExitCommandFail != 0 {
		if msg == "" {
			msg = "the drive refused the self-test command"
		}
		return errors.New("smartctl: " + msg)
	}
	return nil
}

func clampPercent(p int) int { return min(max(p, 0), 100) }
