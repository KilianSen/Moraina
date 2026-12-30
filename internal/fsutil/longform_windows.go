package fsutil

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// LongForm returns path cleaned, with its 8.3 short names (C:\PROGRA~1)
// expanded to the long names as far as the path exists: a part that does
// not (a file deleted meanwhile) is kept as written. Links are not
// followed. A path without "~" is returned cleaned without asking the
// file system.
func LongForm(path string) string {
	clean := filepath.Clean(path)
	if !strings.Contains(clean, "~") {
		return clean
	}
	rest := ""
	for p := clean; ; {
		if long, ok := getLongPathName(p); ok {
			return filepath.Join(long, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return clean
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func getLongPathName(path string) (string, bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", false
	}
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
		switch {
		case err != nil || n == 0:
			return "", false
		case int(n) > len(buf):
			buf = make([]uint16, n)
		default:
			return windows.UTF16ToString(buf[:n]), true
		}
	}
}
