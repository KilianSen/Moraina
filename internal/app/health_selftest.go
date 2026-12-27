package app

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"moraina/internal/health"
)

// SMART self-tests of the drives drive health lists: the drive's firmware
// tests itself in the background; Moraina starts, aborts and watches the
// tests (internal/health, SelfTester). Only drives found by a health
// reading can be asked: a device name from the frontend is looked up
// among them, never opened as given.

// selfTestTimeout bounds one self-test request: a native query, then
// smartctl.
const selfTestTimeout = 2*health.SmartctlTimeout + 5*time.Second

// selfTester is what HealthService needs of health.SelfTester.
type selfTester interface {
	Status(ctx context.Context, dev health.Device) health.SelfTestStatus
	Start(ctx context.Context, dev health.Device, kind health.SelfTestKind, wake bool) error
}

// errUnknownDrive is returned for a device no health reading found.
var errUnknownDrive = errors.New("this drive is not in the drive health list: open drive health again")

// tester returns the self-tester, created at first use.
func (s *HealthService) tester() selfTester {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selftest == nil {
		s.selftest = health.NewSelfTester()
	}
	return s.selftest
}

// knownDevice finds the device among the drives the health readings
// found.
func (s *HealthService) knownDevice(device string) (health.Device, bool) {
	if device == "" {
		return health.Device{}, false
	}
	key := deviceKey(device)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rs := range [][]HealthReport{s.cache, slices.Collect(maps.Values(s.one)), slices.Collect(maps.Values(s.last))} {
		for i := range rs {
			if rs[i].Device != "" && deviceKey(rs[i].Device) == key {
				return health.Device{Path: rs[i].Device, Info: rs[i].Drive}, true
			}
		}
	}
	return health.Device{}, false
}

// SelfTestStatus returns the self-test status and log of a drive, by the
// device its health report names. A drive in standby is not woken: the
// status says it is asleep.
func (s *HealthService) SelfTestStatus(device string) (health.SelfTestStatus, error) {
	dev, ok := s.knownDevice(device)
	if !ok {
		return health.SelfTestStatus{}, errUnknownDrive
	}
	ctx, cancel := context.WithTimeout(context.Background(), selfTestTimeout)
	defer cancel()
	return s.tester().Status(ctx, dev), nil
}

// StartSelfTest starts a self-test ("short" or "extended") on a drive, or
// aborts the one running ("abort"), and returns the status after. It
// needs administrator (root) rights. A drive in standby is woken only with
// wake set (the user confirmed); otherwise the error says it is asleep.
// A server build starts none (errServerMode).
func (s *HealthService) StartSelfTest(device, kind string, wake bool) (health.SelfTestStatus, error) {
	if serverMode {
		return health.SelfTestStatus{}, errServerMode
	}
	k, err := health.ParseSelfTestKind(kind)
	if err != nil {
		return health.SelfTestStatus{}, err
	}
	dev, ok := s.knownDevice(device)
	if !ok {
		return health.SelfTestStatus{}, errUnknownDrive
	}
	ctx, cancel := context.WithTimeout(context.Background(), selfTestTimeout)
	defer cancel()
	t := s.tester()
	if err := t.Start(ctx, dev, k, wake); err != nil {
		return health.SelfTestStatus{}, err
	}
	return t.Status(ctx, dev), nil
}
