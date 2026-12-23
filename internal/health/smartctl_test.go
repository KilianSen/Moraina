package health

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
