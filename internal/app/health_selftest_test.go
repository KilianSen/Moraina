package app

import (
	"context"
	"errors"
	"testing"

	"moraina/internal/health"
	"moraina/internal/settings"
)

// fakeTester records what the service asks of the self-tester.
type fakeTester struct {
	devices []string
	kinds   []health.SelfTestKind
	wake    []bool
	err     error
}

func (f *fakeTester) Status(_ context.Context, dev health.Device) health.SelfTestStatus {
	f.devices = append(f.devices, dev.Path)
	return health.SelfTestStatus{Device: dev.Path, Known: true, Supported: true}
}

func (f *fakeTester) Start(_ context.Context, dev health.Device, kind health.SelfTestKind, wake bool) error {
	f.devices = append(f.devices, dev.Path)
	f.kinds = append(f.kinds, kind)
	f.wake = append(f.wake, wake)
	return f.err
}

func TestSelfTestOnlyKnownDrives(t *testing.T) {
	s, _ := testHealthService(t, settings.Integration{})
	f := &fakeTester{}
	s.selftest = f
	// Before any reading, no device is known: nothing is opened.
	if _, err := s.SelfTestStatus("/dev/nvme0n1"); !errors.Is(err, errUnknownDrive) {
		t.Fatalf("before reading: %v", err)
	}
	s.DrivesHealth()
	st, err := s.SelfTestStatus("/dev/nvme0n1")
	if err != nil || st.Device != "/dev/nvme0n1" {
		t.Fatalf("status = %+v, %v", st, err)
	}
	for _, bad := range []string{"", "/dev/sda", `\\.\PhysicalDrive0`, "/dev/nvme0n1/../sda", "/etc/passwd"} {
		if _, err := s.SelfTestStatus(bad); !errors.Is(err, errUnknownDrive) {
			t.Errorf("status of %q: %v", bad, err)
		}
		if _, err := s.StartSelfTest(bad, "short", false); !errors.Is(err, errUnknownDrive) && !serverMode {
			t.Errorf("start on %q: %v", bad, err)
		}
	}
	if len(f.kinds) != 0 || len(f.devices) != 1 {
		t.Fatalf("asked %v %v", f.devices, f.kinds)
	}
}

func TestStartSelfTest(t *testing.T) {
	if serverMode {
		t.Skip("a server build starts no self-test (TestServerModeOff)")
	}
	s, _ := testHealthService(t, settings.Integration{})
	f := &fakeTester{}
	s.selftest = f
	s.DrivesHealth()
	if _, err := s.StartSelfTest("/dev/nvme0n1", "long", false); err == nil {
		t.Fatal("unknown kind accepted")
	}
	st, err := s.StartSelfTest("/dev/nvme0n1", "extended", true)
	if err != nil || !st.Known {
		t.Fatalf("start = %+v, %v", st, err)
	}
	if len(f.kinds) != 1 || f.kinds[0] != health.SelfTestExtended || !f.wake[0] {
		t.Fatalf("sent %v wake %v", f.kinds, f.wake)
	}
	f.err = health.ErrSelfTestNeedsAdmin
	if _, err := s.StartSelfTest("/dev/nvme0n1", "short", false); !errors.Is(err, health.ErrSelfTestNeedsAdmin) {
		t.Fatalf("not elevated: %v", err)
	}
}
