package health

import (
	"bytes"
	"encoding/xml"
	"errors"
	"strconv"
	"strings"
	"time"
)

// On macOS a disk's I/O counters are the Statistics of the
// IOBlockStorageDriver above its IOMedia, as iostat reads them. They are
// read from `ioreg -r -c IOBlockStorageDriver -d 2 -l -w0 -a` (see
// activity_darwin.go), which prints each driver with its child IOMedia
// (and that one's BSD Name) as an XML property list. Kept free of build constraints so that its tests run
// everywhere.

// parseIoregStatistics reads ioreg's output into each whole disk's I/O
// counters, by BSD name (disk2), taken at at.
func parseIoregStatistics(b []byte, at time.Time) (map[string]ioCounters, error) {
	v, err := decodePlist(b)
	if err != nil {
		return nil, err
	}
	drivers, ok := v.([]any)
	if !ok {
		drivers = []any{v}
	}
	out := map[string]ioCounters{}
	for _, d := range drivers {
		drv, _ := d.(map[string]any)
		stats, ok := drv["Statistics"].(map[string]any)
		if !ok {
			continue
		}
		c, ok := countersOfStatistics(stats, at)
		if !ok {
			continue
		}
		children, _ := drv["IORegistryEntryChildren"].([]any)
		for _, ch := range children {
			media, _ := ch.(map[string]any)
			if name, ok := media["BSD Name"].(string); ok && name != "" {
				out[name] = c
			}
		}
	}
	return out, nil
}

// macBSDName is the BSD name of a macOS device path: disk2 for disk2,
// /dev/disk2 and /dev/rdisk2.
func macBSDName(path string) string {
	name := strings.TrimPrefix(path, "/dev/")
	if strings.HasPrefix(name, "rdisk") {
		name = name[1:]
	}
	return name
}

// countersOfStatistics reads an IOBlockStorageDriver's Statistics; ok is
// false when it holds none of the counts.
func countersOfStatistics(s map[string]any, at time.Time) (ioCounters, bool) {
	var found bool
	num := func(key string) int64 {
		n, ok := s[key].(int64)
		found = found || ok
		return n
	}
	c := ioCounters{
		at:        at,
		reads:     uint32(num("Operations (Read)")), // compared for change only
		writes:    uint32(num("Operations (Write)")),
		bytesRead: num("Bytes (Read)"),
		bytesWrit: num("Bytes (Write)"),
	}
	return c, found
}

// decodePlist reads an XML property list: dictionaries become
// map[string]any, arrays []any, integers int64 (a string if out of
// range), true and false bool, everything else its text.
func decodePlist(b []byte) (any, error) {
	dec := xml.NewDecoder(bytes.NewReader(b))
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local != "plist" {
			return plistValue(dec, se, 0)
		}
	}
}

// maxPlistDepth bounds the nesting decodePlist follows.
const maxPlistDepth = 64

var errPlistDepth = errors.New("property list nested too deeply")

func plistValue(dec *xml.Decoder, se xml.StartElement, depth int) (any, error) {
	switch se.Name.Local {
	case "dict", "array":
		if depth >= maxPlistDepth {
			return nil, errPlistDepth
		}
		if se.Name.Local == "dict" {
			return plistDict(dec, depth)
		}
		return plistArray(dec, depth)
	case "true", "false":
		return se.Name.Local == "true", dec.Skip()
	}
	var s string
	if err := dec.DecodeElement(&s, &se); err != nil {
		return nil, err
	}
	if se.Name.Local == "integer" {
		if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			return n, nil
		}
	}
	return s, nil
}

// plistDict reads a <dict>'s keys and values up to its end.
func plistDict(dec *xml.Decoder, depth int) (map[string]any, error) {
	m := map[string]any{}
	key := ""
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return m, nil
		case xml.StartElement:
			if t.Name.Local == "key" {
				if err := dec.DecodeElement(&key, &t); err != nil {
					return nil, err
				}
				continue
			}
			v, err := plistValue(dec, t, depth+1)
			if err != nil {
				return nil, err
			}
			m[key] = v
		}
	}
}

// plistArray reads an <array>'s values up to its end.
func plistArray(dec *xml.Decoder, depth int) ([]any, error) {
	a := []any{}
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return a, nil
		case xml.StartElement:
			v, err := plistValue(dec, t, depth+1)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
	}
}
