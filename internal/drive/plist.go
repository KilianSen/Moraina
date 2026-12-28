package drive

import (
	"bytes"
	"encoding/xml"
	"strings"
)

// parsePlistDict reads the top-level dictionary of an XML property list
// into strings: <true/> and <false/> become "true" and "false", strings
// and numbers their text. Nested dictionaries and arrays are skipped. It is
// what diskutil info -plist needs, and is kept free of build constraints so
// that its tests run everywhere.
func parsePlistDict(b []byte) map[string]string {
	p := plistReader{dec: xml.NewDecoder(bytes.NewReader(b)), out: map[string]string{}}
	for {
		tok, err := p.dec.Token()
		if err != nil {
			return p.out
		}
		switch t := tok.(type) {
		case xml.StartElement:
			p.start(t)
		case xml.EndElement:
			if t.Name.Local == "dict" || t.Name.Local == "array" {
				p.depth--
				p.key = ""
			}
		}
	}
}

type plistReader struct {
	dec   *xml.Decoder
	out   map[string]string
	depth int // depth of <dict>/<array> nesting
	key   string
}

func (p *plistReader) start(t xml.StartElement) {
	switch t.Name.Local {
	case "dict", "array":
		p.depth++
		p.key = ""
		return
	case "plist":
		return
	}
	if p.depth != 1 {
		_ = p.dec.Skip()
		return
	}
	switch t.Name.Local {
	case "key":
		var s string
		if p.dec.DecodeElement(&s, &t) == nil {
			p.key = s
		}
		return
	case "true", "false":
		if p.key != "" {
			p.out[p.key] = t.Name.Local
		}
		_ = p.dec.Skip()
	default:
		var s string
		if p.dec.DecodeElement(&s, &t) == nil && p.key != "" {
			p.out[p.key] = s
		}
	}
	p.key = ""
}

// fromPlist reads diskutil info's keys. APFS volumes report the physical
// store's medium. TRIM is not reported by diskutil: macOS trims Apple SSDs
// by itself, and others after trimforce enable.
func fromPlist(d map[string]string) Info {
	info := Info{Kind: KindUnknown}
	switch d["SolidState"] {
	case "true":
		info.Kind = KindSSD
	case "false":
		info.Kind = KindHDD
	}
	bus := d["BusProtocol"]
	switch strings.ToLower(bus) {
	case "pci-express", "pci", "apple fabric":
		info.Bus = "NVMe"
	case "sata":
		info.Bus = "SATA"
	case "usb":
		info.Bus = "USB"
	case "disk image":
		info.Bus = "Virtual"
	default:
		info.Bus = bus
	}
	info.Model = strings.TrimSpace(d["MediaName"])
	info.SMARTStatus = strings.TrimSpace(d["SMARTStatus"])
	info.Removable = d["Removable"] == "true" || d["RemovableMedia"] == "true" || d["Internal"] == "false"
	if dev := d["ParentWholeDisk"]; dev != "" {
		info.Device = dev
	} else {
		info.Device = d["DeviceIdentifier"]
	}
	return info
}

// modelFrom returns the whole disk to ask for the medium's name of the
// disk diskutil described in d (read into info), "" if d named it. An APFS
// volume and its snapshots (the system volume "/" is mounted from one)
// name none (MediaName ""); their container, the ParentWholeDisk, gives
// the drive's.
func modelFrom(info Info, d map[string]string) string {
	if info.Model != "" || info.Device == "" || info.Device == d["DeviceIdentifier"] {
		return ""
	}
	return info.Device
}
