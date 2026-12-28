package health

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSmartctlNVMe(t *testing.T) {
	h, err := ParseSmartctl(fixture(t, "smartctl-nvme.json"), 0)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case h.Protocol != ProtocolNVMe, h.Model != "Samsung SSD 980 PRO 1TB", h.Firmware != "5B2QGXA7", h.Capacity != 1000204886016:
		t.Errorf("identity: %+v", h)
	case *h.Temperature != 41, *h.TempWarning != 82, *h.TempCritical != 85:
		t.Errorf("temperatures %d %d %d", *h.Temperature, *h.TempWarning, *h.TempCritical)
	case *h.PercentUsed != 3, h.WearSource != "nvme", *h.AvailableSpare != 100, *h.AvailableSpareThreshold != 10:
		t.Errorf("wear: %+v", h)
	case *h.DataWritten != 27182818*512000, *h.PowerOnHours != 6789, *h.PowerCycles != 1520, *h.UnsafeShutdowns != 87:
		t.Errorf("counters: %+v", h)
	case *h.MediaErrors != 0, *h.ErrorLogEntries != 2481, !*h.SmartPassed, h.Source != SourceSmartctl:
		t.Errorf("status: %+v", h)
	}
}

func TestSmartctlATASSD(t *testing.T) {
	h, err := ParseSmartctl(fixture(t, "smartctl-ata-ssd.json"), 0)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case h.Protocol != ProtocolATA, len(h.Attributes) != 10:
		t.Errorf("protocol %s, %d attributes", h.Protocol, len(h.Attributes))
	case *h.PercentUsed != 4, h.WearSource != "ata:177":
		t.Errorf("wear %d from %s", *h.PercentUsed, h.WearSource)
	case *h.DataWritten != 58593750000*512:
		t.Errorf("written %d", *h.DataWritten)
	case *h.Reallocated != 0, *h.CRCErrors != 3, *h.UnsafeShutdowns != 61, *h.Temperature != 34:
		t.Errorf("counters: %+v", h)
	case h.Pending != nil:
		t.Error("pending sectors invented")
	case !*h.SmartPassed:
		t.Error("failed")
	}
}

func TestSmartctlFailingHDD(t *testing.T) {
	// Exit status 0x58: disk failing, pre-fail attribute at threshold,
	// error log entries. Not fatal: the data is there.
	h, err := ParseSmartctl(fixture(t, "smartctl-ata-hdd-failing.json"), 0x58)
	if err != nil {
		t.Fatal(err)
	}
	if *h.SmartPassed || *h.Reallocated != 2104 || *h.Pending != 16 || *h.Uncorrectable != 8 {
		t.Errorf("verdict and counters: %+v", h)
	}
	if *h.Temperature != 35 || h.PercentUsed != nil || *h.UnsafeShutdowns != 77 {
		t.Errorf("temperature %v wear %v unsafe %v", h.Temperature, h.PercentUsed, h.UnsafeShutdowns)
	}
	if !h.Attributes[2].Failing {
		t.Error("attribute 5 not failing")
	}
	// The exit status in the JSON counts when the process's is not known.
	h, err = ParseSmartctl(fixture(t, "smartctl-ata-hdd-failing.json"), 0)
	if err != nil || *h.SmartPassed {
		t.Errorf("from the JSON exit status: %v %v", err, h.SmartPassed)
	}
}

func TestSmartctlFatal(t *testing.T) {
	_, err := ParseSmartctl(fixture(t, "smartctl-open-failed.json"), 2)
	if !errors.Is(err, errNeedsAdmin) {
		t.Errorf("open failure: %v", err)
	}
	h, err := ParseSmartctl(fixture(t, "smartctl-standby.json"), 2)
	if !errors.Is(err, ErrAsleep) || !h.Asleep {
		t.Errorf("standby: %v", err)
	}
	if _, err := ParseSmartctl([]byte("smartctl 6.6 usage"), 1); err == nil {
		t.Error("not JSON accepted")
	}
	for code, fatal := range map[int]bool{0: false, 1: true, 2: true, 3: true, 4: false, 8: false, 0x40: false, 0xC0: false, 0x42: true} {
		if SmartctlFatal(code) != fatal {
			t.Errorf("SmartctlFatal(%#x) = %v", code, !fatal)
		}
	}
}

func TestSmartctlDevice(t *testing.T) {
	for _, c := range []struct{ goos, dev, want string }{
		{"windows", `\\.\PhysicalDrive0`, "/dev/pd0"},
		{"windows", `\\.\PHYSICALDRIVE12`, "/dev/pd12"},
		{"windows", `\\?\Volume{1234}`, ""},
		{"linux", "/dev/nvme0n1", "/dev/nvme0n1"},
		{"linux", "tmpfs", ""},
		{"darwin", "disk3", "/dev/disk3"},
		{"darwin", "/dev/disk0", "/dev/disk0"},
	} {
		if got := SmartctlDevice(c.goos, c.dev); got != c.want {
			t.Errorf("SmartctlDevice(%s, %q) = %q, want %q", c.goos, c.dev, got, c.want)
		}
	}
}

func TestMerge(t *testing.T) {
	native := Health{Protocol: ProtocolSCSI, Model: "Samsung SSD 870 EVO 1TB", Serial: "X", Temperature: new(30), Source: SourceNative, NeedsAdmin: true}
	s, err := ParseSmartctl(fixture(t, "smartctl-ata-ssd.json"), 0)
	if err != nil {
		t.Fatal(err)
	}
	merge(&native, s)
	switch {
	case native.Protocol != ProtocolATA:
		t.Errorf("protocol %s", native.Protocol)
	case *native.Temperature != 30, native.Serial != "X":
		t.Error("native values overwritten")
	case native.PercentUsed == nil, len(native.Attributes) == 0, native.Source != SourceBoth, native.NeedsAdmin:
		t.Errorf("merged: %+v", native)
	}
	failed := Health{SmartPassed: new(true)}
	merge(&failed, Health{SmartPassed: new(false)})
	if *failed.SmartPassed {
		t.Error("smartctl's failure lost")
	}
}

func TestDeviceID(t *testing.T) {
	a := DeviceID("Samsung  SSD 870", "S6PT123", `\\.\PhysicalDrive0`)
	if a != DeviceID("Samsung SSD 870", " S6PT123 ", `\\.\PhysicalDrive3`) {
		t.Error("ID depends on the device name or spacing")
	}
	if a == DeviceID("Samsung SSD 870", "S6PT124", "") {
		t.Error("different serials, same ID")
	}
	if len(a) != 17 || a[0] != 'd' {
		t.Errorf("ID %q", a)
	}
	for _, id := range []string{a, DeviceID("m", "", "/dev/sda")} {
		if strings.Contains(id, "S6PT") {
			t.Error("the serial shows in the ID")
		}
	}
}

// smartctl fails an NVMe drive on its temperature bit; that is a
// temperature warning, not a failing drive.
func TestSmartctlNVMeTemperatureBitNotFailing(t *testing.T) {
	out := `{"smartctl":{"exit_status":8},"device":{"protocol":"NVMe"},"model_name":"Hot SSD",
		"smart_status":{"passed":false},
		"nvme_smart_health_information_log":{"critical_warning":2,"temperature":84,"available_spare":100,"available_spare_threshold":10,"percentage_used":1}}`
	h, err := ParseSmartctl([]byte(out), 8)
	if err != nil {
		t.Fatal(err)
	}
	if h.SmartPassed == nil || !*h.SmartPassed {
		t.Errorf("temperature bit failed the drive: %v", h.SmartPassed)
	}
	out = strings.Replace(out, `"critical_warning":2`, `"critical_warning":6`, 1) // + reliability
	h, _ = ParseSmartctl([]byte(out), 8)
	if h.SmartPassed == nil || *h.SmartPassed {
		t.Errorf("reliability bit did not fail the drive: %v", h.SmartPassed)
	}
}

// The Device Statistics count logical sectors: 4096 bytes on a 4Kn drive.
func TestSmartctlDevStatsLogicalSector(t *testing.T) {
	out := `{"smartctl":{"exit_status":0},"device":{"protocol":"ATA"},"model_name":"4Kn Disk","logical_block_size":4096,
		"ata_device_statistics":{"pages":[
			{"number":1,"table":[{"offset":24,"value":1000,"flags":{"valid":true}},{"offset":40,"value":10,"flags":{"valid":true}}]},
			{"number":4,"table":[{"offset":8,"value":3,"flags":{"valid":true}}]}]}}`
	h, err := ParseSmartctl([]byte(out), 0)
	if err != nil {
		t.Fatal(err)
	}
	if h.DataWritten == nil || *h.DataWritten != 4_096_000 || *h.DataRead != 40_960 {
		t.Errorf("written %v read %v", h.DataWritten, h.DataRead)
	}
	if h.ReportedUncorrectable == nil || *h.ReportedUncorrectable != 3 || h.Uncorrectable != nil {
		t.Errorf("reported uncorrectable %v uncorrectable %v", h.ReportedUncorrectable, h.Uncorrectable)
	}
}

// Elevated, smartctl never comes from PATH (on Windows never at all), and a
// candidate must pass the ownership check.
func TestFindSmartctlElevated(t *testing.T) {
	dir := t.TempDir()
	planted := filepath.Join(dir, "planted", "smartctl")
	system := filepath.Join(dir, "system", "smartctl")
	for _, p := range []string{planted, system} {
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lookPath := func(string) (string, error) { return planted, nil }
	trusted := func(p string) bool { return p == system }
	if got := findSmartctl(true, lookPath, []string{planted, system}, trusted); got != system {
		t.Errorf("elevated: %q, want the trusted system copy", got)
	}
	if got := findSmartctl(true, lookPath, []string{planted}, trusted); got != "" {
		t.Errorf("elevated took an untrusted candidate: %q", got)
	}
	got := findSmartctl(false, lookPath, []string{system}, trusted)
	if runtime.GOOS == "windows" {
		if got != system {
			t.Errorf("windows used PATH: %q", got)
		}
	} else if got != planted {
		t.Errorf("unelevated unix should use PATH: %q", got)
	}
	if got := findSmartctl(false, func(string) (string, error) { return "", errors.New("none") }, []string{filepath.Join(dir, "missing"), system}, trusted); got != system {
		t.Errorf("fallback to candidates: %q", got)
	}
	for _, c := range smartctlCandidates() {
		if !filepath.IsAbs(c) {
			t.Errorf("candidate not absolute: %q", c)
		}
		if runtime.GOOS == "windows" && !strings.Contains(strings.ToLower(c), `\smartmontools\bin\`) {
			t.Errorf("candidate outside smartmontools: %q", c)
		}
	}
}

// As root, an installed smartctl that fails the ownership check is named
// (for the advice) unless a trusted one is used instead.
func TestRefusedSmartctl(t *testing.T) {
	dir := t.TempDir()
	brew := filepath.Join(dir, "brew", "smartctl")
	ports := filepath.Join(dir, "ports", "smartctl")
	for _, p := range []string{brew, ports} {
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	trusted := func(p string) bool { return p == ports }
	missing := filepath.Join(dir, "missing", "smartctl")
	if got := refusedSmartctl(true, []string{missing, brew}, trusted); got != brew {
		t.Errorf("refused: %q, want %q", got, brew)
	}
	if got := refusedSmartctl(true, []string{brew, ports}, trusted); got != "" {
		t.Errorf("a trusted smartctl is used, nothing refused: %q", got)
	}
	if got := refusedSmartctl(false, []string{brew}, trusted); got != "" {
		t.Errorf("unelevated refuses nothing: %q", got)
	}
}

func TestRootOnlyWritable(t *testing.T) {
	for _, c := range []struct {
		uid  uint32
		mode os.FileMode
		want bool
	}{
		{0, 0o755, true}, {0, 0o775, false}, {0, 0o757, false}, {501, 0o755, false}, {0, os.ModeDir | 0o755, true},
	} {
		if got := rootOnlyWritable(c.uid, c.mode); got != c.want {
			t.Errorf("rootOnlyWritable(%d, %v) = %v", c.uid, c.mode, got)
		}
	}
}

// A wait that never returns (a smartctl stuck in uninterruptible I/O) is
// abandoned grace after the context ends.
func TestWaitAbandonable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	block := make(chan struct{})
	defer close(block)
	start := time.Now()
	ok, _ := waitAbandonable(ctx, func() error { <-block; return nil }, 20*time.Millisecond)
	if ok || time.Since(start) > 5*time.Second {
		t.Errorf("stuck wait: ok %v after %v", ok, time.Since(start))
	}
	want := errors.New("exit 4")
	ok, err := waitAbandonable(context.Background(), func() error { return want }, time.Second)
	if !ok || !errors.Is(err, want) {
		t.Errorf("finished wait: %v %v", ok, err)
	}
}

// A drive that reports no rotation rate is not taken for an SSD on that
// alone: a hard disk with attribute 231 (a temperature on some) must not
// get an endurance figure from it.
func TestSmartctlNoRotationRateHDD(t *testing.T) {
	out := `{"smartctl":{"exit_status":0},"device":{"protocol":"ATA"},"model_name":"Old Disk",
		"ata_smart_attributes":{"table":[
			{"id":4,"name":"Start_Stop_Count","value":100,"worst":100,"thresh":20,"raw":{"value":12}},
			{"id":231,"name":"Temperature_Celsius","value":60,"worst":50,"thresh":0,"raw":{"value":40}}]}}`
	h, err := ParseSmartctl([]byte(out), 0)
	if err != nil {
		t.Fatal(err)
	}
	if h.PercentUsed != nil {
		t.Errorf("hard disk without rotation rate got wear %d%% from %s", *h.PercentUsed, h.WearSource)
	}
	// An SSD with SSD_Life_Left still gets it.
	ssd := `{"smartctl":{"exit_status":0},"device":{"protocol":"ATA"},"model_name":"Some SSD",
		"ata_smart_attributes":{"table":[
			{"id":231,"name":"SSD_Life_Left","value":90,"worst":90,"thresh":0,"raw":{"value":90}}]}}`
	h, err = ParseSmartctl([]byte(ssd), 0)
	if err != nil {
		t.Fatal(err)
	}
	if h.PercentUsed == nil || *h.PercentUsed != 10 {
		t.Errorf("SSD wear = %v", h.PercentUsed)
	}
	// 231 not named as a life value is not taken even on an SSD.
	odd := `{"smartctl":{"exit_status":0},"device":{"protocol":"ATA"},"model_name":"Some SSD","rotation_rate":0,
		"ata_smart_attributes":{"table":[
			{"id":231,"name":"Temperature_Celsius","value":60,"worst":50,"thresh":0,"raw":{"value":40}}]}}`
	h, err = ParseSmartctl([]byte(odd), 0)
	if err != nil {
		t.Fatal(err)
	}
	if h.PercentUsed != nil {
		t.Errorf("231 named Temperature_Celsius read as wear: %d", *h.PercentUsed)
	}
}

func TestSmartctlHarmlessMessage(t *testing.T) {
	// smartctl 7.5 on an Apple silicon Mac's internal SSD: exit status 4.
	const appleLog = "Read 1 entries from Error Information Log failed: GetLogPage failed: system=0x38, sub=0x0, code=745"
	out := `{"smartctl":{"exit_status":4,"messages":[{"string":"` + appleLog + `","severity":"error"}]},` +
		`"device":{"name":"disk0","protocol":"NVMe"},"model_name":"APPLE SSD AP0512Z",` +
		`"smart_status":{"passed":true},"nvme_smart_health_information_log":{"percentage_used":1,"available_spare":100}}`
	h, err := ParseSmartctl([]byte(out), 4)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "darwin" {
		if len(h.Notes) != 0 {
			t.Errorf("notes: %q", h.Notes)
		}
	} else if len(h.Notes) != 1 || !strings.Contains(h.Notes[0], "Error Information Log") {
		t.Errorf("notes: %q", h.Notes)
	}
	if h.PercentUsed == nil || *h.PercentUsed != 1 {
		t.Errorf("data: %+v", h)
	}

	for _, c := range []struct {
		goos, msg string
		want      bool
	}{
		{"darwin", appleLog, true},
		{"darwin", "Read 16 entries from Error Information Log failed: GetLogPage failed: system=0x38, sub=0x0, code=745", true},
		{"linux", appleLog, false},
		{"windows", appleLog, false},
		{"darwin", "Read NVMe SMART/Health Information failed: GetLogPage failed: system=0x38, sub=0x0, code=745", false},
		{"darwin", "Read Self-test Log failed: GetLogPage failed", false},
		{"darwin", "", false},
	} {
		if got := harmlessSmartctlMessage(c.goos, c.msg); got != c.want {
			t.Errorf("%s %q: %v", c.goos, c.msg, got)
		}
	}

	// A real error next to it is kept.
	out = strings.Replace(out, `"severity":"error"}]`, `"severity":"error"},{"string":"Read Self-test Log failed","severity":"error"}]`, 1)
	h, err = ParseSmartctl([]byte(out), 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Notes) != 1 || !strings.HasSuffix(h.Notes[0], "Read Self-test Log failed") {
		t.Errorf("notes: %q", h.Notes)
	}
}
