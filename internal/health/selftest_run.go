package health

import (
	"cmp"
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"time"

	"moraina/internal/elevate"
)

// selfTestNativeTimeout bounds one native self-test query or command.
const selfTestNativeTimeout = 10 * time.Second

// Errors of starting a self-test, for the user.
var (
	ErrSelfTestNeedsAdmin  = errors.New("starting a self-test needs administrator (root) rights")
	ErrSelfTestAsleep      = errors.New("the drive is asleep: starting a self-test wakes it up, confirm to go ahead")
	ErrSelfTestMayBeAsleep = errors.New("the drive may be asleep: starting a self-test would wake it up, confirm to go ahead")
	ErrSelfTestRunning     = errors.New("a self-test is already running on this drive: abort it first")
	ErrSelfTestNoSupport   = errors.New("this drive does not do self-tests")
	ErrSelfTestNoWay       = errors.New("self-tests on this drive need smartctl (smartmontools), which is not installed")
	ErrSelfTestBusy        = errors.New("the drive is still answering an earlier request")
)

// selfTestOps are a platform's native self-test commands; selftest_*.go
// give them (nativeSelfTestOps).
type selfTestOps struct {
	// status reads the self-test status natively, never waking a
	// sleeping drive (it reports Asleep instead); errSelfTestUnsupported
	// when there is no native way for this drive.
	status func(dev Device) (SelfTestStatus, error)
	// canStart says whether start can send a test to a drive of this
	// protocol natively.
	canStart func(dev Device, p Protocol) bool
	// start sends the command; errSelfTestUnsupported when there is no
	// native way.
	start func(dev Device, kind SelfTestKind) error
}

// SelfTester runs and watches self-tests: natively where the OS lets it,
// else through smartctl. It never sends two commands to one drive at a
// time. The zero value is not ready: use NewSelfTester.
type SelfTester struct {
	elevated func() bool
	smartctl func() string
	native   selfTestOps
	run      func(ctx context.Context, smartctl string, args []string) ([]byte, int, error)
	goos     string
	now      func() time.Time
	// bounded runs a native call, giving up after the timeout.
	bounded func(ctx context.Context, fn func()) bool

	mu   sync.Mutex
	busy map[string]bool
	// stuck are the devices with a native call given up on that has not
	// returned yet: nothing more is sent to them until it does.
	stuck map[string]bool
}

// NewSelfTester returns a SelfTester for this system.
func NewSelfTester() *SelfTester {
	return &SelfTester{
		elevated: elevate.IsElevated,
		smartctl: FindSmartctl,
		native:   nativeSelfTestOps(),
		run:      runSmartctlArgs,
		goos:     runtime.GOOS,
		now:      time.Now,
		bounded:  runBounded,
	}
}

// lock marks dev busy; false if it already is.
func (t *SelfTester) lock(dev Device) bool {
	key := strings.ToLower(dev.Path)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.busy[key] || t.stuck[key] {
		return false
	}
	if t.busy == nil {
		t.busy = map[string]bool{}
	}
	t.busy[key] = true
	return true
}

func (t *SelfTester) unlock(dev Device) {
	t.mu.Lock()
	delete(t.busy, strings.ToLower(dev.Path))
	t.mu.Unlock()
}

// call runs a native call on dev through bounded. If it is given up on,
// dev stays busy until fn returns, as Reader does with a stuck read.
func (t *SelfTester) call(ctx context.Context, dev Device, fn func()) bool {
	key := strings.ToLower(dev.Path)
	returned, abandoned := false, false
	ok := t.bounded(ctx, func() {
		fn()
		t.mu.Lock()
		returned = true
		if abandoned {
			delete(t.stuck, key)
		}
		t.mu.Unlock()
	})
	if !ok {
		t.mu.Lock()
		if !returned {
			abandoned = true
			if t.stuck == nil {
				t.stuck = map[string]bool{}
			}
			t.stuck[key] = true
		}
		t.mu.Unlock()
	}
	return ok
}

// Status reads dev's self-test status and log.
func (t *SelfTester) Status(ctx context.Context, dev Device) SelfTestStatus {
	if !t.lock(dev) {
		st := SelfTestStatus{Device: dev.Path, Protocol: ProtocolUnknown, Progress: -1, Log: []SelfTestEntry{}}
		st.note(ErrSelfTestBusy.Error())
		return t.finish(st, dev, "")
	}
	defer t.unlock(dev)
	return t.status(ctx, dev)
}

func (t *SelfTester) status(ctx context.Context, dev Device) SelfTestStatus {
	smartctl := ""
	if t.smartctl != nil {
		smartctl = t.smartctl()
	}
	if IsVirtual(dev) {
		st := SelfTestStatus{Device: dev.Path, Protocol: ProtocolUnknown, Progress: -1, Log: []SelfTestEntry{}}
		st.note("A virtual disk has no self-tests: its physical drive is the host's to test.")
		return t.finish(st, dev, smartctl)
	}
	var notes []string
	st, err := t.nativeStatus(ctx, dev)
	switch {
	case err == nil && (st.Known || st.Asleep):
		// The drive answered, or is asleep and must not be woken (not
		// by smartctl either).
		return t.finish(st, dev, smartctl)
	case err == nil:
		notes = st.Notes
	case !errors.Is(err, errSelfTestUnsupported):
		notes = append(notes, "Asking the drive natively failed: "+err.Error())
	}
	native := st
	// Unelevated on Windows, smartctl cannot ask a disk whether it is in
	// standby either (see Read): it is not run then. Nor on a disk whose
	// power mode could not be read and that is not in use: smartctl's
	// -n standby would be ignored where CHECK POWER MODE gets no answer.
	skip := (t.goos == "windows" && native.NeedsAdmin && (t.elevated == nil || !t.elevated())) || native.PowerUnknown
	if sd := SmartctlDevice(t.goos, dev.Path); smartctl != "" && sd != "" && !skip {
		out, code, rerr := t.run(ctx, smartctl, smartctlStatusArgs(sd))
		if rerr == nil {
			var s SelfTestStatus
			s, rerr = parseSmartctlSelfTest(out, code, t.now().Unix())
			if rerr == nil {
				s.Notes = append(notes, s.Notes...)
				return t.finish(s, dev, smartctl)
			}
			if errors.Is(rerr, ErrAsleep) {
				s.Notes = notes
				s.note(ErrAsleep.Error())
				return t.finish(s, dev, smartctl)
			}
		}
		if errors.Is(rerr, errNeedsAdmin) {
			native.NeedsAdmin = true
		} else {
			notes = append(notes, "smartctl: "+rerr.Error())
		}
	}
	if native.Log == nil {
		native = SelfTestStatus{Device: dev.Path, Protocol: native.Protocol, NeedsAdmin: native.NeedsAdmin, Progress: -1, Log: []SelfTestEntry{}, PowerUnknown: native.PowerUnknown}
	}
	native.Notes = notes
	return t.finish(native, dev, smartctl)
}

// nativeStatus runs the native status query within selfTestNativeTimeout.
func (t *SelfTester) nativeStatus(ctx context.Context, dev Device) (SelfTestStatus, error) {
	if t.native.status == nil {
		return SelfTestStatus{}, errSelfTestUnsupported
	}
	var st SelfTestStatus
	var err error
	if !t.call(ctx, dev, func() { st, err = t.native.status(dev) }) {
		return SelfTestStatus{}, errors.New("the drive did not answer in time")
	}
	if err == nil {
		st.Via = "native"
		dateLog(st.Log, st.PowerOnHours, t.now().Unix(), st.Protocol == ProtocolATA)
	}
	return st, err
}

// finish fills in what follows from the rest: who may start a test, and
// how.
func (t *SelfTester) finish(st SelfTestStatus, dev Device, smartctl string) SelfTestStatus {
	st.Device = dev.Path
	if st.Protocol == "" {
		st.Protocol = ProtocolUnknown
	}
	if st.Log == nil {
		st.Log = []SelfTestEntry{}
	}
	if st.Notes == nil {
		st.Notes = []string{}
	}
	st.Elevated = t.elevated != nil && t.elevated()
	st.ReadAt = t.now().Unix()
	switch {
	case t.native.canStart != nil && t.native.canStart(dev, st.Protocol):
		st.StartVia = "native"
	case smartctl != "" && SmartctlDevice(t.goos, dev.Path) != "":
		st.StartVia = "smartctl"
	}
	if !st.Elevated && !IsVirtual(dev) {
		st.NeedsAdmin = true
		if t.goos != "windows" {
			if sd := SmartctlDevice(t.goos, dev.Path); sd != "" {
				st.SudoCommand = "sudo " + shellWord(cmp.Or(smartctl, "smartctl")) + " -t short " + shellWord(sd)
			}
		}
	}
	unknownOK := !st.Known && !st.Asleep && st.Protocol != ProtocolUnknown
	st.CanStart = st.Elevated && st.StartVia != "" && (st.Supported || unknownOK || st.Asleep)
	return st
}

// Start starts (or, with SelfTestAbort, aborts) a self-test on dev. A
// drive found asleep is woken only if wake is set: the user confirmed.
func (t *SelfTester) Start(ctx context.Context, dev Device, kind SelfTestKind, wake bool) error {
	if _, err := ParseSelfTestKind(string(kind)); err != nil {
		return err
	}
	if t.elevated == nil || !t.elevated() {
		return ErrSelfTestNeedsAdmin
	}
	if IsVirtual(dev) {
		return ErrSelfTestNoSupport
	}
	if !t.lock(dev) {
		return ErrSelfTestBusy
	}
	defer t.unlock(dev)
	st := t.status(ctx, dev)
	switch {
	case st.Asleep && !wake:
		return ErrSelfTestAsleep
	case st.PowerUnknown && !wake:
		return ErrSelfTestMayBeAsleep
	case kind != SelfTestAbort && st.Known && !st.Supported:
		return ErrSelfTestNoSupport
	case kind != SelfTestAbort && st.Running:
		return ErrSelfTestRunning
	case st.StartVia == "":
		return ErrSelfTestNoWay
	}
	if st.StartVia == "native" {
		var err error
		if !t.call(ctx, dev, func() { err = t.native.start(dev, kind) }) {
			return errors.New("the drive did not answer in time")
		}
		if !errors.Is(err, errSelfTestUnsupported) {
			return err
		}
	}
	smartctl := ""
	if t.smartctl != nil {
		smartctl = t.smartctl()
	}
	sd := SmartctlDevice(t.goos, dev.Path)
	if smartctl == "" || sd == "" {
		return ErrSelfTestNoWay
	}
	args, err := smartctlStartArgs(kind, sd, wake)
	if err != nil {
		return err
	}
	out, code, err := t.run(ctx, smartctl, args)
	if err != nil {
		return err
	}
	return parseSmartctlStart(out, code)
}

// shellWord quotes s for a POSIX shell where it needs it.
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
