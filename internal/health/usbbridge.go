package health

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// BridgeKind is how health data gets through a USB storage bridge.
type BridgeKind int

// Bridge kinds.
const (
	// BridgeNone: not behind a USB bridge (or not known to be).
	BridgeNone BridgeKind = iota
	// BridgeUnknown: a USB bridge not in the table; SAT is tried, as most
	// USB-to-SATA bridges implement it.
	BridgeUnknown
	// BridgeSAT: a USB-to-SATA bridge known to translate ATA PASS-THROUGH.
	BridgeSAT
	// BridgeJMicronNVMe, BridgeRealtekNVMe and BridgeASMediaNVMe:
	// USB-to-NVMe bridges that pass NVMe admin commands only through a
	// vendor-specific SCSI command, which smartctl implements (-d
	// sntjmicron, sntrealtek, sntasmedia). Moraina leaves those to
	// smartctl: the protocols are not publicly specified, and getting a
	// vendor command wrong on a bridge is not worth the risk.
	BridgeJMicronNVMe
	BridgeRealtekNVMe
	BridgeASMediaNVMe
	// BridgeNoPassThrough: a bridge known to pass no health data at all.
	BridgeNoPassThrough
)

// Bridge is the USB bridge a disk sits behind.
type Bridge struct {
	VID, PID uint16
	Kind     BridgeKind
	// Name is the bridge chip, "" if unknown.
	Name string
}

// IsUSB reports whether there is a USB bridge.
func (b Bridge) IsUSB() bool { return b.Kind != BridgeNone }

// IsNVMe reports whether the bridge is a USB-to-NVMe bridge.
func (b Bridge) IsNVMe() bool {
	return b.Kind == BridgeJMicronNVMe || b.Kind == BridgeRealtekNVMe || b.Kind == BridgeASMediaNVMe
}

// TriesSAT reports whether ATA pass-through is worth sending: to SATA
// bridges known or not, and to the NVMe bridges that take a SATA drive
// too (the Realtek RTL9210 does; the others reject the command, which is
// harmless).
func (b Bridge) TriesSAT() bool {
	switch b.Kind {
	case BridgeUnknown, BridgeSAT, BridgeRealtekNVMe:
		return true
	case BridgeNone, BridgeJMicronNVMe, BridgeASMediaNVMe, BridgeNoPassThrough:
	}
	return false
}

// SmartctlType is the smartctl -d type for the bridge, "" to let smartctl
// pick.
func (b Bridge) SmartctlType() string {
	switch b.Kind {
	case BridgeSAT:
		return "sat"
	case BridgeJMicronNVMe:
		return "sntjmicron"
	case BridgeRealtekNVMe:
		return "sntrealtek"
	case BridgeASMediaNVMe:
		return "sntasmedia"
	case BridgeNone, BridgeUnknown, BridgeNoPassThrough:
	}
	return ""
}

// Label names the bridge for notes: "JMicron JMS583 (152d:0583)".
func (b Bridge) Label() string {
	id := fmt.Sprintf("%04x:%04x", b.VID, b.PID)
	if b.Name == "" {
		return "USB bridge " + id
	}
	return b.Name + " (" + id + ")"
}

// usbBridges are USB storage bridges by vendor and product ID, as the
// chip makers and the USB ID repository list them. Bridges not listed are
// tried with SAT.
var usbBridges = map[[2]uint16]Bridge{
	// JMicron.
	{0x152d, 0x0583}: {Kind: BridgeJMicronNVMe, Name: "JMicron JMS583"},
	{0x152d, 0x0562}: {Kind: BridgeJMicronNVMe, Name: "JMicron JMS583"},
	{0x152d, 0x0567}: {Kind: BridgeSAT, Name: "JMicron JMS567"},
	{0x152d, 0x0576}: {Kind: BridgeSAT, Name: "JMicron JMS576"},
	{0x152d, 0x0578}: {Kind: BridgeSAT, Name: "JMicron JMS578"},
	{0x152d, 0x0579}: {Kind: BridgeSAT, Name: "JMicron JMS579"},
	{0x152d, 0x1561}: {Kind: BridgeSAT, Name: "JMicron JMS561"},
	// Realtek.
	{0x0bda, 0x9210}: {Kind: BridgeRealtekNVMe, Name: "Realtek RTL9210"},
	// ASMedia.
	{0x174c, 0x2362}: {Kind: BridgeASMediaNVMe, Name: "ASMedia ASM2362"},
	{0x174c, 0x2364}: {Kind: BridgeASMediaNVMe, Name: "ASMedia ASM2364"},
	{0x174c, 0x55aa}: {Kind: BridgeSAT, Name: "ASMedia ASM105x/115x"},
	{0x174c, 0x1153}: {Kind: BridgeSAT, Name: "ASMedia ASM1153"},
	{0x174c, 0x225c}: {Kind: BridgeSAT, Name: "ASMedia ASM1352"},
	{0x174c, 0x235c}: {Kind: BridgeSAT, Name: "ASMedia ASM1352R"},
}

// BridgeFor returns the bridge with this USB vendor and product ID.
func BridgeFor(vid, pid uint16) Bridge {
	b, ok := usbBridges[[2]uint16{vid, pid}]
	if !ok {
		b = Bridge{Kind: BridgeUnknown}
	}
	b.VID, b.PID = vid, pid
	return b
}

var vidPID = regexp.MustCompile(`(?i)VID_([0-9a-f]{4})&PID_([0-9a-f]{4})`)

// bridgeFromInstanceID reads the vendor and product ID from a Windows
// device instance ID: USB\VID_152D&PID_0583\0123456789AB.
func bridgeFromInstanceID(id string) (Bridge, bool) {
	m := vidPID.FindStringSubmatch(id)
	if m == nil || !strings.HasPrefix(strings.ToUpper(id), "USB") {
		return Bridge{}, false
	}
	vid, _ := strconv.ParseUint(m[1], 16, 16)
	pid, _ := strconv.ParseUint(m[2], 16, 16)
	return BridgeFor(uint16(vid), uint16(pid)), true
}

// bridgeFromSysfs reads idVendor and idProduct as sysfs gives them: four
// hex digits each.
func bridgeFromSysfs(vendor, product string) (Bridge, bool) {
	vid, err1 := strconv.ParseUint(strings.TrimSpace(vendor), 16, 16)
	pid, err2 := strconv.ParseUint(strings.TrimSpace(product), 16, 16)
	if err1 != nil || err2 != nil {
		return Bridge{}, false
	}
	return BridgeFor(uint16(vid), uint16(pid)), true
}

// noteBridge says what a USB bridge let through, for a drive behind one
// whose health could not be read natively.
func noteBridge(h *Health, b Bridge, smartctl string) {
	switch {
	case b.IsNVMe() && smartctl == "":
		h.note("The drive sits behind a " + b.Label() + " USB-to-NVMe bridge. Its health passes only through the bridge's own commands, which Moraina leaves to smartctl (smartmontools): install it to read this drive.")
	case b.IsNVMe():
		h.note("The drive sits behind a " + b.Label() + " USB-to-NVMe bridge; smartctl reads it with -d " + b.SmartctlType() + ".")
	case b.Kind == BridgeNoPassThrough:
		h.note("This USB enclosure (" + b.Label() + ") doesn't pass health data through.")
	default:
		h.note("This USB enclosure (" + b.Label() + ") doesn't pass health data through: it did not answer the standard ATA pass-through.")
	}
}
