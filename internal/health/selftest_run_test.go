package health

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"moraina/internal/drive"
)

// fakeDrive is a drive in firmware: it runs a test when told to and
// counts down as it is asked. Nothing here reaches a real device.
type fakeDrive struct {
	mu       sync.Mutex
	asleep   bool
	running  SelfTestKind
	progress int
	log      []SelfTestEntry
	sent     []SelfTestKind
	// fail is the result of the next test to finish.
	fail     bool
	statuses int
}

func (f *fakeDrive) ops(protocol Protocol, native bool) selfTestOps {
	return selfTestOps{
		status: func(Device) (SelfTestStatus, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.statuses++
			st := SelfTestStatus{Protocol: protocol, Progress: -1, PowerOnHours: new(int64(500))}
			if f.asleep {
				st.Asleep = true
				return st, nil
			}
			st.Known, st.Supported, st.ShortMinutes, st.ExtendedMinutes = true, true, 2, 180
			if f.running != "" {
				f.progress += 40
				if f.progress >= 100 {
					e := SelfTestEntry{Kind: f.running, Result: ResultPassed, PowerOnHours: new(int64(500))}
					if f.fail {
						e.Result, e.FailingLBA = ResultFailed, new(int64(4242))
					}
					f.log = append([]SelfTestEntry{e}, f.log...)
					f.running, f.progress = "", 0
				} else {
					st.Running, st.RunningKind, st.Progress = true, f.running, f.progress
				}
			}
			st.Log = slices.Clone(f.log)
			return st, nil
		},
		canStart: func(Device, Protocol) bool { return native },
		start: func(_ Device, kind SelfTestKind) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.sent = append(f.sent, kind)
			f.asleep = false
			if kind == SelfTestAbort {
				if f.running != "" {
					f.log = append([]SelfTestEntry{{Kind: f.running, Result: ResultAborted}}, f.log...)
				}
				f.running, f.progress = "", 0
				return nil
			}
			f.running, f.progress = kind, 0
			return nil
		},
	}
}

func newTestTester(f *fakeDrive, elevated bool, protocol Protocol, native bool) *SelfTester {
	return &SelfTester{
		elevated: func() bool { return elevated },
		smartctl: func() string { return "" },
		native:   f.ops(protocol, native),
		run: func(context.Context, string, []string) ([]byte, int, error) {
			return nil, 0, errors.New("smartctl must not run")
		},
		goos:    "linux",
		now:     func() time.Time { return time.Unix(1_000_000, 0) },
		bounded: func(_ context.Context, fn func()) bool { fn(); return true },
	}
}

var testDev = Device{Path: "/dev/sda", Info: drive.Info{Bus: "SATA", Kind: drive.KindHDD}}

func TestSelfTesterStartProgressDone(t *testing.T) {
	f := &fakeDrive{}
	tt := newTestTester(f, true, ProtocolATA, true)
	ctx := context.Background()
	st := tt.Status(ctx, testDev)
	if !st.CanStart || st.StartVia != "native" || st.Running || !st.Elevated || st.NeedsAdmin || st.SudoCommand != "" {
		t.Fatalf("idle = %+v", st)
	}
	if err := tt.Start(ctx, testDev, SelfTestShort, false); err != nil {
		t.Fatal(err)
	}
	st = tt.Status(ctx, testDev)
	if !st.Running || st.Progress != 40 || st.RunningKind != SelfTestShort {
		t.Fatalf("running = %+v", st)
	}
	if err := tt.Start(ctx, testDev, SelfTestExtended, false); !errors.Is(err, ErrSelfTestRunning) {
		t.Fatalf("second start: %v", err)
	}
	st = tt.Status(ctx, testDev) // 80% … the status before Start counted too
	if st.Running {
		st = tt.Status(ctx, testDev)
	}
	if st.Running || len(st.Log) != 1 || st.Log[0].Result != ResultPassed || st.Log[0].At != 1_000_000 {
		t.Fatalf("done = %+v", st)
	}
	if !slices.Equal(f.sent, []SelfTestKind{SelfTestShort}) {
		t.Fatalf("sent %v", f.sent)
	}
}

func TestSelfTesterFailed(t *testing.T) {
	f := &fakeDrive{fail: true}
	tt := newTestTester(f, true, ProtocolNVMe, true)
	ctx := context.Background()
	if err := tt.Start(ctx, testDev, SelfTestExtended, false); err != nil {
		t.Fatal(err)
	}
	var st SelfTestStatus
	for range 4 {
		if st = tt.Status(ctx, testDev); !st.Running {
			break
		}
	}
	if len(st.Log) != 1 || st.Log[0].Result != ResultFailed || *st.Log[0].FailingLBA != 4242 {
		t.Fatalf("failed = %+v", st)
	}
}

func TestSelfTesterAbort(t *testing.T) {
	f := &fakeDrive{}
	tt := newTestTester(f, true, ProtocolATA, true)
	ctx := context.Background()
	if err := tt.Start(ctx, testDev, SelfTestExtended, false); err != nil {
		t.Fatal(err)
	}
	if err := tt.Start(ctx, testDev, SelfTestAbort, false); err != nil {
		t.Fatal(err)
	}
	st := tt.Status(ctx, testDev)
	if st.Running || len(st.Log) != 1 || st.Log[0].Result != ResultAborted {
		t.Fatalf("aborted = %+v", st)
	}
	if !slices.Equal(f.sent, []SelfTestKind{SelfTestExtended, SelfTestAbort}) {
		t.Fatalf("sent %v", f.sent)
	}
}

func TestSelfTesterNotElevated(t *testing.T) {
	f := &fakeDrive{}
	tt := newTestTester(f, false, ProtocolATA, true)
	ctx := context.Background()
	st := tt.Status(ctx, testDev)
	if st.CanStart || !st.NeedsAdmin || st.SudoCommand != "sudo smartctl -t short /dev/sda" {
		t.Fatalf("unelevated = %+v", st)
	}
	if err := tt.Start(ctx, testDev, SelfTestShort, true); !errors.Is(err, ErrSelfTestNeedsAdmin) {
		t.Fatalf("start: %v", err)
	}
	if len(f.sent) != 0 {
		t.Fatalf("sent %v", f.sent)
	}
	// Windows restarts as administrator instead: no sudo command.
	tt.goos = "windows"
	if st := tt.Status(ctx, Device{Path: `\\.\PhysicalDrive0`}); st.SudoCommand != "" {
		t.Fatalf("windows sudo %q", st.SudoCommand)
	}
}

func TestSelfTesterAsleep(t *testing.T) {
	f := &fakeDrive{asleep: true}
	tt := newTestTester(f, true, ProtocolATA, true)
	ctx := context.Background()
	st := tt.Status(ctx, testDev)
	if !st.Asleep || st.Known || !st.CanStart {
		t.Fatalf("asleep = %+v", st)
	}
	if err := tt.Start(ctx, testDev, SelfTestShort, false); !errors.Is(err, ErrSelfTestAsleep) {
		t.Fatalf("start without wake: %v", err)
	}
	if len(f.sent) != 0 {
		t.Fatal("a sleeping drive was sent a test without the user's go-ahead")
	}
	if err := tt.Start(ctx, testDev, SelfTestShort, true); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.sent, []SelfTestKind{SelfTestShort}) {
		t.Fatalf("sent %v", f.sent)
	}
}

func TestSelfTesterSmartctlFallback(t *testing.T) {
	f := &fakeDrive{}
	tt := newTestTester(f, true, ProtocolNVMe, false) // no native start (Windows NVMe)
	tt.goos = "windows"
	tt.smartctl = func() string { return `C:\Program Files\smartmontools\bin\smartctl.exe` }
	var calls [][]string
	tt.run = func(_ context.Context, _ string, args []string) ([]byte, int, error) {
		calls = append(calls, args)
		return []byte(`{"smartctl":{"exit_status":0}}`), 0, nil
	}
	dev := Device{Path: `\\.\PhysicalDrive1`, Info: drive.Info{Bus: "NVMe"}}
	ctx := context.Background()
	st := tt.Status(ctx, dev)
	if st.StartVia != "smartctl" || !st.CanStart || st.Via != "native" {
		t.Fatalf("status = %+v", st)
	}
	if err := tt.Start(ctx, dev, SelfTestExtended, false); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || !slices.Equal(calls[0], []string{"-j", "-n", "standby", "-t", "long", "/dev/pd1"}) {
		t.Fatalf("smartctl calls %v", calls)
	}
	if len(f.sent) != 0 {
		t.Fatal("native start used")
	}
}

func TestSelfTesterSmartctlStatus(t *testing.T) {
	tt := newTestTester(&fakeDrive{}, true, ProtocolUnknown, false)
	tt.native = selfTestOps{} // macOS: nothing native
	tt.goos = "darwin"
	tt.smartctl = func() string { return "/usr/local/sbin/smartctl" }
	tt.run = func(_ context.Context, _ string, args []string) ([]byte, int, error) {
		if !slices.Contains(args, "selftest") || args[len(args)-1] != "/dev/disk2" {
			t.Errorf("args %v", args)
		}
		b := readFixture(t, "smartctl-selftest-ata-running.json")
		return b, 0, nil
	}
	st := tt.Status(context.Background(), Device{Path: "disk2"})
	if st.Via != "smartctl" || !st.Running || st.Progress != 40 || st.StartVia != "smartctl" || !st.CanStart {
		t.Fatalf("status = %+v", st)
	}
	// Asleep through smartctl: reported, nothing else.
	tt.run = func(context.Context, string, []string) ([]byte, int, error) {
		return readFixture(t, "smartctl-selftest-standby.json"), 2, nil
	}
	if st := tt.Status(context.Background(), Device{Path: "disk2"}); !st.Asleep {
		t.Fatalf("standby = %+v", st)
	}
}

func TestSelfTesterNoWay(t *testing.T) {
	tt := newTestTester(&fakeDrive{}, true, ProtocolNVMe, false)
	err := tt.Start(context.Background(), testDev, SelfTestShort, false)
	if !errors.Is(err, ErrSelfTestNoWay) {
		t.Fatalf("start: %v", err)
	}
}

func TestSelfTesterRefusesBadInput(t *testing.T) {
	f := &fakeDrive{}
	tt := newTestTester(f, true, ProtocolATA, true)
	ctx := context.Background()
	if err := tt.Start(ctx, testDev, "conveyance", false); err == nil {
		t.Fatal("conveyance accepted")
	}
	virt := Device{Path: "/dev/vda", Info: drive.Info{Bus: "Virtual"}}
	if err := tt.Start(ctx, virt, SelfTestShort, true); !errors.Is(err, ErrSelfTestNoSupport) {
		t.Fatalf("virtual: %v", err)
	}
	if st := tt.Status(ctx, virt); st.CanStart || len(st.Notes) == 0 {
		t.Fatalf("virtual status = %+v", st)
	}
	if len(f.sent) != 0 || f.statuses != 0 {
		t.Fatal("a virtual disk was asked")
	}
}

func TestSelfTesterBusy(t *testing.T) {
	f := &fakeDrive{}
	tt := newTestTester(f, true, ProtocolATA, true)
	release := make(chan struct{})
	entered := make(chan struct{})
	inner := tt.native.status
	tt.native.status = func(dev Device) (SelfTestStatus, error) {
		close(entered)
		<-release
		return inner(dev)
	}
	done := make(chan struct{})
	go func() {
		tt.Status(context.Background(), testDev)
		close(done)
	}()
	<-entered
	if err := tt.Start(context.Background(), testDev, SelfTestShort, false); !errors.Is(err, ErrSelfTestBusy) {
		t.Fatalf("start while busy: %v", err)
	}
	if st := tt.Status(context.Background(), testDev); !strings.Contains(strings.Join(st.Notes, " "), "earlier request") {
		t.Fatalf("status while busy = %+v", st)
	}
	close(release)
	<-done
}

func TestSelfTesterTimeout(t *testing.T) {
	tt := newTestTester(&fakeDrive{}, true, ProtocolATA, true)
	tt.bounded = func(context.Context, func()) bool { return false } // the drive never answers
	st := tt.Status(context.Background(), testDev)
	if st.Known || !strings.Contains(strings.Join(st.Notes, " "), "in time") {
		t.Fatalf("status = %+v", st)
	}
}

// A native call given up on keeps the drive busy until it returns: nothing
// more is sent to it meanwhile.
func TestSelfTesterStuckStaysBusy(t *testing.T) {
	tt := newTestTester(&fakeDrive{}, true, ProtocolATA, true)
	release := make(chan struct{})
	done := make(chan struct{})
	tt.bounded = func(_ context.Context, fn func()) bool {
		go func() {
			<-release
			fn()
			close(done)
		}()
		return false
	}
	if st := tt.Status(context.Background(), testDev); !strings.Contains(strings.Join(st.Notes, " "), "in time") {
		t.Fatalf("status = %+v", st)
	}
	tt.bounded = func(_ context.Context, fn func()) bool { fn(); return true }
	if err := tt.Start(context.Background(), testDev, SelfTestShort, false); !errors.Is(err, ErrSelfTestBusy) {
		t.Fatalf("start while the last call is stuck: %v", err)
	}
	if st := tt.Status(context.Background(), testDev); !strings.Contains(strings.Join(st.Notes, " "), "earlier request") {
		t.Fatalf("status while stuck = %+v", st)
	}
	close(release)
	<-done
	if st := tt.Status(context.Background(), testDev); !st.Known {
		t.Fatalf("status after the stuck call returned = %+v", st)
	}
}

func TestRunBounded(t *testing.T) {
	if !runBounded(context.Background(), func() {}) {
		t.Fatal("quick call given up on")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	block := make(chan struct{})
	defer close(block)
	if runBounded(ctx, func() { <-block }) {
		t.Fatal("blocked call reported done")
	}
}

func TestShellWord(t *testing.T) {
	for in, want := range map[string]string{
		"/dev/sda":               "/dev/sda",
		"/opt/my tools/smartctl": `'/opt/my tools/smartctl'`,
		"it's":                   `'it'\''s'`,
		"":                       "''",
	} {
		if got := shellWord(in); got != want {
			t.Errorf("shellWord(%q) = %q", in, got)
		}
	}
}

// A drive whose power mode could not be read natively (powerUnknownStatus)
// can still be started natively, once the user confirmed waking it.
func TestSelfTesterPowerUnknown(t *testing.T) {
	f := &fakeDrive{}
	tester := newTestTester(f, true, ProtocolATA, true)
	ops := tester.native
	ops.status = func(Device) (SelfTestStatus, error) {
		return powerUnknownStatus(SelfTestStatus{Progress: -1}), nil
	}
	tester.native = ops
	st := tester.Status(context.Background(), testDev)
	if st.Protocol != ProtocolATA || !st.CanStart || st.StartVia != "native" || st.Asleep || !st.PowerUnknown || len(st.Notes) != 1 {
		t.Fatalf("status: %+v", st)
	}
	// smartctl is installed but not run: its -n standby would be ignored
	// where CHECK POWER MODE gets no answer.
	ran := false
	tester.smartctl = func() string { return "/usr/sbin/smartctl" }
	tester.run = func(context.Context, string, []string) ([]byte, int, error) {
		ran = true
		return nil, 0, errors.New("must not run")
	}
	if st := tester.Status(context.Background(), testDev); ran || !st.PowerUnknown || len(st.Notes) != 1 {
		t.Fatalf("smartctl ran %v: %+v", ran, st)
	}
	tester.run = func(context.Context, string, []string) ([]byte, int, error) {
		return nil, 0, errors.New("smartctl must not run")
	}
	if err := tester.Start(context.Background(), testDev, SelfTestShort, false); !errors.Is(err, ErrSelfTestMayBeAsleep) || len(f.sent) != 0 {
		t.Fatalf("start unconfirmed: %v, sent %v", err, f.sent)
	}
	if !strings.Contains(ErrSelfTestMayBeAsleep.Error(), "asleep") {
		t.Error("the app asks to confirm waking on errors that say asleep")
	}
	if err := tester.Start(context.Background(), testDev, SelfTestShort, true); err != nil || len(f.sent) != 1 {
		t.Fatalf("start confirmed: %v, sent %v", err, f.sent)
	}
}
