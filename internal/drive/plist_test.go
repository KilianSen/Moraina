package drive

import (
	"os"
	"path/filepath"
	"testing"
)

const diskutilPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>BusProtocol</key>
	<string>Apple Fabric</string>
	<key>DeviceIdentifier</key>
	<string>disk3s5</string>
	<key>Internal</key>
	<true/>
	<key>MediaName</key>
	<string>APPLE SSD AP0512Z</string>
	<key>ParentWholeDisk</key>
	<string>disk3</string>
	<key>Partitions</key>
	<array>
		<dict>
			<key>SolidState</key>
			<false/>
		</dict>
	</array>
	<key>SMARTStatus</key>
	<string>Verified</string>
	<key>SolidState</key>
	<true/>
	<key>TotalSize</key>
	<integer>494384795648</integer>
</dict>
</plist>`

func TestParsePlistDict(t *testing.T) {
	d := parsePlistDict([]byte(diskutilPlist))
	want := map[string]string{
		"BusProtocol": "Apple Fabric", "DeviceIdentifier": "disk3s5", "Internal": "true",
		"MediaName": "APPLE SSD AP0512Z", "ParentWholeDisk": "disk3", "SolidState": "true",
		"TotalSize": "494384795648",
	}
	for k, v := range want {
		if d[k] != v {
			t.Errorf("%s = %q, want %q", k, d[k], v)
		}
	}
	if _, ok := d["Partitions"]; ok {
		t.Errorf("nested array leaked into the top level: %q", d["Partitions"])
	}
}

func TestFromPlist(t *testing.T) {
	info := fromPlist(parsePlistDict([]byte(diskutilPlist)))
	if info.Kind != KindSSD || info.Bus != "NVMe" || info.Model != "APPLE SSD AP0512Z" || info.Device != "disk3" || info.Removable || info.SMARTStatus != "Verified" {
		t.Errorf("got %+v", info)
	}
	hdd := fromPlist(map[string]string{"SolidState": "false", "BusProtocol": "USB", "Internal": "false"})
	if hdd.Kind != KindHDD || hdd.Bus != "USB" || !hdd.Removable {
		t.Errorf("got %+v", hdd)
	}
	if k := fromPlist(map[string]string{}).Kind; k != KindUnknown {
		t.Errorf("empty plist: kind %q", k)
	}
}

func TestParsePlistGarbage(t *testing.T) {
	if d := parsePlistDict([]byte("not xml <<<")); len(d) != 0 {
		t.Errorf("got %v", d)
	}
}

func TestModelFrom(t *testing.T) {
	// Captured on an Apple silicon Mac (UUIDs replaced): "/" is mounted
	// from a snapshot of an APFS volume, which names no medium; its
	// container disk3 names the drive.
	read := func(name string) map[string]string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return parsePlistDict(b)
	}
	root := read("diskutil-info-root-snapshot.plist")
	info := fromPlist(root)
	if info.Model != "" || info.Device != "disk3" || info.Kind != KindSSD || info.Bus != "NVMe" || info.SMARTStatus != "Verified" {
		t.Errorf("snapshot: %+v", info)
	}
	if got := modelFrom(info, root); got != "disk3" {
		t.Errorf("snapshot: ask %q, want disk3", got)
	}
	container := read("diskutil-info-apfs-container.plist")
	info = fromPlist(container)
	if info.Model != "APPLE SSD AP0512Z" || info.Device != "disk3" {
		t.Errorf("container: %+v", info)
	}
	if got := modelFrom(info, container); got != "" {
		t.Errorf("container: ask %q", got)
	}
	// A whole disk without a name is not asked again.
	if got := modelFrom(Info{Device: "disk4"}, map[string]string{"DeviceIdentifier": "disk4"}); got != "" {
		t.Errorf("whole disk: ask %q", got)
	}
}
