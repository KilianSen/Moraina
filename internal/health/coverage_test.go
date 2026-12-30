package health

import (
	"strings"
	"testing"

	"moraina/internal/drive"
)

func TestCoverageAdvice(t *testing.T) {
	jms := BridgeFor(0x152d, 0x0583)
	cases := []struct {
		name  string
		in    AdviceInput
		title string
	}{
		{"nvme bridge without smartctl", AdviceInput{Health: Health{bridge: jms}, OS: "linux"}, "Behind a USB-to-NVMe bridge"},
		{"sat refused", AdviceInput{Health: Health{bridge: BridgeFor(0x1234, 1), behind: behindBridge, Smartctl: "smartctl"}, OS: "linux"}, "USB enclosure hides the health data"},
		{"raid elevated", AdviceInput{Health: Health{behind: behindRAID, Smartctl: "smartctl"}, OS: "windows", Elevated: true}, "Behind a RAID controller"},
		{"spaces", AdviceInput{Health: Health{Virtual: true, behind: behindSpaces}, OS: "windows"}, "Storage Spaces disk"},
		{"spaces with members", AdviceInput{Health: Health{Virtual: true, behind: behindSpacesMembers}, OS: "windows"}, "Storage Spaces disk"},
	}
	for _, c := range cases {
		got := Advise(c.in)
		if len(got) != 1 || got[0].Title != c.title {
			t.Errorf("%s: %s", c.name, titles(got))
		}
	}
	// Unelevated behind RST, administrator rights come first: RST passes
	// SMART through for drives that are no RAID member.
	got := Advise(AdviceInput{Health: Health{behind: behindRAID, NeedsAdmin: true}, OS: "windows"})
	if len(got) != 1 || got[0].Title != "Needs administrator rights" {
		t.Errorf("raid unelevated: %s", titles(got))
	}
	// With data, no coverage advice.
	got = Advise(AdviceInput{Health: Health{bridge: jms, behind: behindBridge, Temperature: new(30), Protocol: ProtocolNVMe, Smartctl: "smartctl"}, OS: "linux", Kind: drive.KindSSD})
	if strings.Contains(titles(got), "USB") {
		t.Errorf("with data: %s", titles(got))
	}
}

func TestExpandMembers(t *testing.T) {
	md := Disk{Device{Path: "/dev/sda", Info: drive.Info{Device: "/dev/sda", Array: "md0 (raid1)", Members: []drive.Info{
		{Device: "/dev/sda", Bus: "SATA"}, {Device: "/dev/sdb", Bus: "SATA"},
	}}}, []string{"/srv"}}
	other := Disk{Device{Path: "/dev/sdb", Info: drive.Info{Device: "/dev/sdb"}}, []string{"/backup"}}
	got := expandMembers([]Disk{md, other}, nil)
	if len(got) != 2 || got[0].Path != "/dev/sda" || got[1].Path != "/dev/sdb" || got[0].Member != "md0 (raid1)" {
		t.Fatalf("got %+v", got)
	}
	if len(got[1].Volumes) != 2 || got[1].Volumes[0] != "/srv" || got[1].Volumes[1] != "/backup" {
		t.Errorf("volumes %v", got[1].Volumes)
	}

	spaces := Disk{Device{Path: `\\.\PhysicalDrive5`, Info: drive.Info{Bus: "Storage Spaces"}}, []string{`D:\`}}
	members := func(d Disk) []Disk {
		if d.Info.Bus != "Storage Spaces" {
			return nil
		}
		return []Disk{
			{Path: `\\.\PhysicalDrive1`, Member: "the Storage Spaces disk Data"},
			{Path: `\\.\PhysicalDrive2`, Member: "the Storage Spaces disk Data"},
		}
	}
	got = expandMembers([]Disk{spaces}, members)
	if len(got) != 3 || got[0].Member == "" || got[1].Path != `\\.\PhysicalDrive1` || len(got[2].Volumes) != 1 {
		t.Errorf("spaces: %+v", got)
	}
}

func TestMacSMARTStatus(t *testing.T) {
	h := Health{}
	applyMacSMARTStatus(&h, "Verified")
	if h.SmartPassed == nil || !*h.SmartPassed || !h.HasData() || h.Source != SourceNative {
		t.Errorf("verified: %+v", h)
	}
	h = Health{}
	applyMacSMARTStatus(&h, "Failing")
	if h.SmartPassed == nil || *h.SmartPassed {
		t.Errorf("failing: %+v", h)
	}
	h = Health{}
	applyMacSMARTStatus(&h, "Not Supported")
	if h.HasData() || len(h.Notes) != 1 {
		t.Errorf("not supported: %+v", h)
	}
	// smartctl's failing verdict wins over diskutil's verified one.
	h = Health{}
	applyMacSMARTStatus(&h, "Verified")
	merge(&h, Health{SmartPassed: new(false), Source: SourceSmartctl})
	if *h.SmartPassed || h.Source != SourceBoth {
		t.Errorf("merged: %v %s", *h.SmartPassed, h.Source)
	}
}

func TestPhysicalDiskParsing(t *testing.T) {
	// As scripting WMI gives them: small integers as int32, uint64 as a
	// string, OperationalStatus as an array.
	p := map[string]any{
		"DeviceId": "3", "FriendlyName": "ST4000VN008-2DR166", "SerialNumber": " ZDH0000 ",
		"MediaType": int32(3), "BusType": int32(11), "HealthStatus": int32(0),
		"OperationalStatus": []any{int32(2)}, "Size": "4000787030016",
	}
	d, ok := spacesMemberProps(p, "Data")
	if !ok || d.Path != `\\.\PhysicalDrive3` || d.Info.Kind != drive.KindHDD || d.Info.Bus != "SATA" || d.Member != "the Storage Spaces disk Data" {
		t.Errorf("member: %+v %v", d, ok)
	}
	h := Health{}
	applyPhysicalDisk(&h, p)
	if h.Model != "ST4000VN008-2DR166" || h.Serial != "ZDH0000" || h.Capacity != 4000787030016 || h.SmartPassed != nil || len(h.Notes) != 1 {
		t.Errorf("healthy: %+v", h)
	}
	p["HealthStatus"] = int32(1)
	p["OperationalStatus"] = []any{int32(2), int32(5)}
	h = Health{}
	applyPhysicalDisk(&h, p)
	if h.SmartPassed == nil || *h.SmartPassed || !strings.Contains(h.Notes[0], "predictive failure") {
		t.Errorf("predicted failure: %+v", h)
	}
	if _, ok := spacesMemberProps(map[string]any{"DeviceId": ""}, ""); ok {
		t.Error("member without a disk number")
	}
}

func TestReliabilityCounter(t *testing.T) {
	h := Health{Protocol: ProtocolNVMe}
	ok := applyReliability(&h, map[string]any{
		"Temperature": uint8(41), "Wear": uint8(3), "PowerOnHours": "8123",
		"ReadErrorsUncorrected": "0", "WriteErrorsUncorrected": "0",
	})
	if !ok || *h.Temperature != 41 || *h.PercentUsed != 3 || *h.PowerOnHours != 8123 || h.MediaErrors == nil || *h.MediaErrors != 0 {
		t.Errorf("counters: %+v", h)
	}
	// All zero: a driver that fills in nothing.
	h = Health{}
	if applyReliability(&h, map[string]any{"Temperature": uint8(0), "Wear": uint8(0), "PowerOnHours": "0", "ReadErrorsUncorrected": "0"}) || h.PercentUsed != nil || h.ReportedUncorrectable != nil {
		t.Errorf("zeros: %+v", h)
	}
	// What the drive gave natively is kept.
	h = Health{Temperature: new(35)}
	applyReliability(&h, map[string]any{"Temperature": uint8(50)})
	if *h.Temperature != 35 {
		t.Errorf("native temperature replaced: %d", *h.Temperature)
	}
}
