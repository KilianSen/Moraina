package report

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Units chooses how FormatSize shows byte counts, like the app's setting.
type Units string

const (
	// Binary units: powers of 1024, KiB, MiB, GiB.
	Binary Units = "binary"
	// Decimal units: powers of 1000, kB, MB, GB.
	Decimal Units = "decimal"
)

var unitNames = map[Units][]string{
	Binary:  {"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"},
	Decimal: {"B", "kB", "MB", "GB", "TB", "PB", "EB"},
}

// FormatSize formats a byte count with three significant figures, the way
// the app does (frontend/src/lib/format.ts): "1.23 GiB", "512 B".
func FormatSize(n int64, u Units) string {
	if n < 0 {
		return "-" + FormatSize(-n, u)
	}
	names, ok := unitNames[u]
	base := 1024.0
	if !ok {
		names = unitNames[Binary]
	} else if u == Decimal {
		base = 1000
	}
	if float64(n) < base {
		return strconv.FormatInt(n, 10) + " B"
	}
	v := float64(n)
	i := 0
	for v >= base && i < len(names)-1 {
		v /= base
		i++
	}
	decimals := func(v float64) int {
		switch {
		case v >= 100:
			return 0
		case v >= 10:
			return 1
		}
		return 2
	}
	round := func(v float64) float64 {
		p := math.Pow10(decimals(v))
		return math.Round(v*p) / p
	}
	// Rounding can carry into the next unit (1023.9 KiB → 1024 KiB).
	if r := round(v); r >= base && i < len(names)-1 {
		v /= base
		i++
	}
	return strconv.FormatFloat(v, 'f', decimals(round(v)), 64) + " " + names[i]
}

// errEnough stops WriteText at its line limit.
var errEnough = errors.New("enough lines")

// WriteText writes the report tree as indented text, one entry per line
// with its size and share of its folder: what "Copy tree as text" puts on
// the clipboard. Names are escaped with EscapeControl, so a name cannot
// break the lines or reorder them with bidirectional overrides. With
// maxLines > 0 it stops after that many entries and says so.
func WriteText(w io.Writer, r *Report, u Units, maxLines int) error {
	bw := bufio.NewWriter(w)
	var werr error
	lines := 0
	err := r.Walk(Visitor{Enter: func(e *Entry) error {
		if maxLines > 0 && lines >= maxLines {
			return errEnough
		}
		lines++
		name := EscapeControl(e.Name)
		switch e.Type {
		case "dir":
			if e.Depth > 0 {
				name += "/"
			}
		case "link":
			name += "  [link]"
		case "mount":
			name += "/  [other drive]"
		case "more":
			name = "(" + name + ")"
		}
		if e.Error {
			name += "  [unreadable]"
		}
		size := FormatSize(SizeIn(r.opts.Mode, e.Size, e.Alloc), u)
		line := fmt.Sprintf("%s%s  %s", strings.Repeat("  ", e.Depth), name, size)
		if e.Depth > 0 {
			line += fmt.Sprintf("  %.1f%%", e.Percent)
		}
		if e.Type == "dir" && e.Files > 0 {
			line += "  " + Plural(int(min(e.Files, math.MaxInt32)), "file")
		}
		_, werr = bw.WriteString(line + "\n")
		return werr
	}})
	if errors.Is(err, errEnough) {
		_, err = fmt.Fprintf(bw, "… cut off after %s lines\n", Thousands(int64(maxLines)))
	}
	if err != nil {
		return err
	}
	return bw.Flush()
}

// EscapeControl makes s safe to show as one line of plain text: control
// characters (C0, DEL and C1, which include the ANSI escape introducers),
// Unicode bidirectional overrides and bytes that are not UTF-8 are shown as
// Go escapes (\t, \n, \x1b, \u202e, \xff), so a file name can neither break
// a table's alignment, send escape sequences to a terminal, nor make
// "evil\u202Efdp.exe" read as "evilexe.pdf".
func EscapeControl(s string) string {
	clean := true
	for i := range len(s) {
		if c := s[i]; c < 0x20 || c >= 0x7f {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case (r >= 0x80 && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x200e || r == 0x200f || r == 0x061c:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}
