// Package snapshot saves a scan to a file and reads it back, so that it can
// be opened later without scanning again, compared with a later scan of the
// same folder, or made on another computer (moraina-cli scan --snapshot)
// and opened in the GUI.
//
// # File format (version 1)
//
// A .moraina file is a header followed by a gzip stream:
//
//	magic    8 bytes  "Moraina\x1a"
//	major    uint16   little endian; readers refuse a major they do not know
//	minor    uint16   little endian; additions that older readers can skip
//	metaLen  uint32   little endian, at most 1 MiB
//	meta     metaLen bytes of JSON (Meta); unknown fields are ignored
//	body     gzip (one member): the records, then the trailer
//
// The body holds one record per node in pre-order: a directory, then its
// children (each followed by its subtree), sorted by scan.NameOrder. Integers
// are varints (encoding/binary; "zigzag" = signed varint):
//
//	bits     uvarint: bits 0-7 the scan.Rec* flags up to RecExcluded
//	         (unknown ones are ignored), bit 8 a tag follows, bit 9 a link
//	         target follows, bit 10 scan.RecFollowed (since 1.1), bit 11
//	         scan.RecLinked (since 1.2); higher bits are ignored
//	name     uvarint length + bytes (the root's is unused)
//	mtime    zigzag: modification time (unix seconds) minus the previous
//	         record's
//	tag      uvarint, if bit 8: the cleanup rule that matched (patterns.Tag)
//	target   uvarint length + bytes, if bit 9: where a link points
//	then, for a directory (RecDir):
//	children uvarint: how many child records follow
//	or for anything else:
//	size     uvarint: logical size in bytes
//	alloc    zigzag: allocated size minus size
//
// A directory's totals are not stored; they are the sums over its subtree.
// The trailer is the number of records as a uvarint and the 4 bytes
// "\x00END". Anything after the gzip member, a record count that does not
// match, or a gzip checksum error makes the file corrupt.
//
// New flags that add no fields may be given to unused bits without a new
// version; anything that adds a field needs a new minor version if old
// readers can skip it, else a new major.
//
// Minor versions: 1.0 the first; 1.1 adds the hidden (bit 6), excluded
// (bit 7) and followed (bit 10) flags and Meta.Rules. A 1.0 reader reads a
// 1.1 file without them (an excluded folder then counts as an empty
// folder); a 1.1 reader reads a 1.0 file as before. 1.2 adds the linked
// flag (bit 11: a further hard link, whose data is counted on another
// file); older readers ignore it, as they ignore every bit above 10, and
// read such a file as a file allocating nothing (as before 1.2, when it
// was not saved).
//
// Tags index the rules the scan used (Meta.Rules, by ID; a file without
// them used patterns.Default's), which a reader may map to its own rules
// with scan.Tree.Retag.
package snapshot

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"moraina/internal/fileops"
	"moraina/internal/scan"
)

// Ext is the extension of snapshot files.
const Ext = ".moraina"

const (
	magic        = "Moraina\x1a"
	major        = 1
	minor        = 2
	maxMeta      = 1 << 20
	maxName      = 1 << 14
	maxTarget    = 1 << 15
	bitTag       = 1 << 8
	bitTarget    = 1 << 9
	bitFollowed  = 1 << 10
	bitLinked    = 1 << 11
	recFlagsMask = 0xff
	trailerMark  = "\x00END"
)

// ErrCorrupt is returned for files that are damaged or truncated.
var ErrCorrupt = scan.ErrCorrupt

// ErrNotSnapshot is returned for files that are not snapshots at all.
var ErrNotSnapshot = errors.New("not a Moraina snapshot")

// Meta describes the scan a snapshot holds. It is stored as JSON, so
// fields can be added freely.
type Meta struct {
	RootPath string `json:"rootPath"`
	// Host is the computer's name, OS its runtime.GOOS.
	Host string `json:"host"`
	OS   string `json:"os"`
	// Method is how the folder was read (e.g. "mft"), "" for the default.
	Method string `json:"method,omitempty"`
	// TakenAt is when the scan started, in unix milliseconds.
	TakenAt   int64 `json:"takenAt"`
	ElapsedMs int64 `json:"elapsedMs"`
	Files     int64 `json:"files"`
	Dirs      int64 `json:"dirs"`
	Bytes     int64 `json:"bytes"`
	Alloc     int64 `json:"alloc"`
	Errors    int64 `json:"errors"`
	Denied    int64 `json:"denied"`
	// Cancelled: the scan was stopped before it finished, so the totals
	// are too small.
	Cancelled   bool     `json:"cancelled"`
	DeniedPaths []string `json:"deniedPaths,omitempty"`
	// Generator names the program that wrote the file.
	Generator string `json:"generator,omitempty"`
	// Rules are the IDs of the cleanup rules the records' tags refer to,
	// in tag order (tag t is Rules[t-1]); empty in files before 1.1, whose
	// tags are those of patterns.Default.
	Rules []string `json:"rules,omitempty"`
	// InstallID identified the Moraina installation (and user) that made
	// the scan, in files of earlier versions (see LegacyInstallID). It is
	// no longer written: it proved nothing, as every file carried it.
	InstallID string `json:"installId,omitempty"`
	// Volume identifies the volume the root was on when it was scanned
	// (fileops.VolumeID), "" if unknown.
	Volume string `json:"volume,omitempty"`
	// Seal vouches that this installation wrote the file and nobody
	// changed it since (see seal.go); "" if it was not sealed.
	Seal string `json:"seal,omitempty"`
	// Sealed is set by the reader once the whole file was read and its
	// seal checked out. Never stored.
	Sealed bool `json:"-"`
	// Minor is the file's minor format version, set by the reader (0 for
	// an imported JSON report). Never stored. Before 1.2 the further hard
	// links of a file were not flagged (see the package comment).
	Minor int `json:"-"`
	// trusted: MetaFor described a scan this installation trusts (a live
	// scan, or a saved one trusted as made here), so WriteFile seals it.
	trusted bool
}

// Progress returns the totals as a finished scan reports them.
func (m *Meta) Progress() scan.Progress {
	return scan.Progress{
		RootPath: m.RootPath, Files: m.Files, Dirs: m.Dirs, Bytes: m.Bytes, Alloc: m.Alloc,
		Errors: m.Errors, Denied: m.Denied, ElapsedMs: m.ElapsedMs, Done: true, Cancelled: m.Cancelled,
	}
}

// Hostname is this computer's name, "" if unknown.
func Hostname() string {
	h, _ := os.Hostname()
	return h
}

// IsLocal reports whether a snapshot made on host was made on this computer.
// An unknown host is not.
func IsLocal(host string) bool {
	return host != "" && strings.EqualFold(host, Hostname())
}

// IsAbsAnywhere reports whether path is absolute on some system: it starts
// with "/", a drive letter and a separator, or "\\" (a UNC path).
func IsAbsAnywhere(path string) bool {
	switch {
	case strings.HasPrefix(path, "/"), IsUNC(path):
		return true
	case len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/'):
		c := path[0] | 0x20
		return c >= 'a' && c <= 'z'
	}
	return false
}

// IsUNC reports whether path is a Windows network path (\\server\share).
func IsUNC(path string) bool {
	return len(path) > 2 && (path[0] == '\\' || path[0] == '/') && (path[1] == '\\' || path[1] == '/')
}

// windowsNames reports whether the names in a snapshot come from a Windows
// file system: it says it was made on Windows, or (without a system) its
// root is a Windows path.
func windowsNames(m *Meta) bool {
	if m.OS != "" {
		return m.OS == "windows"
	}
	return !strings.HasPrefix(m.RootPath, "/")
}

// FoldCase reports whether names that differ only in case are the same
// file on os (a runtime.GOOS): Windows, and macOS by default.
func FoldCase(goos string) bool {
	return goos == "windows" || goos == "darwin"
}

// MetaFor describes a finished scan for saving it. A scan read back from a
// snapshot keeps its origin's host, system and time; only a live scan, or
// a saved one trusted as made here, is sealed when written (WriteFile), so
// that saving a scan from elsewhere never makes it trusted.
func MetaFor(sc *scan.Scan, generator string) Meta {
	p := sc.Progress()
	m := Meta{
		RootPath: sc.Tree.RootPath, Host: Hostname(), OS: runtime.GOOS,
		TakenAt: sc.StartedAt().UnixMilli(), ElapsedMs: p.ElapsedMs,
		Files: p.Files, Dirs: p.Dirs, Bytes: p.Bytes, Alloc: p.Alloc,
		Errors: p.Errors, Denied: p.Denied, Cancelled: p.Cancelled,
		DeniedPaths: sc.DeniedPaths(20), Generator: generator, Method: p.Method,
		Rules: sc.Tree.RuleIDs(),
	}
	if o := sc.Origin(); o != nil {
		m.Host, m.OS, m.TakenAt, m.Volume = o.Host, o.OS, o.TakenAt, o.Volume
		m.trusted = !o.Remote
		return m
	}
	m.trusted = true
	m.Volume, _ = fileops.VolumeID(sc.Tree.RootPath)
	return m
}

func corrupt(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrCorrupt, fmt.Sprintf(format, args...))
}
