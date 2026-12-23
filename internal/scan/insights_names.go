package scan

import (
	"strings"
)

// Name heuristics for Insights: archive names, numbered sequences, version
// and copy folders, log files. They look at names only, never at contents.

// archiveSuffixes are the archive extensions recognized next to a folder
// of the same name, longest first so that ".tar.gz" wins over ".gz".
var archiveSuffixes = []string{
	".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst", ".tgz", ".tbz2", ".txz", ".zip", ".7z", ".rar", ".tar",
}

// archiveStem returns the name of an archive without its extension, or ""
// if the name is not an archive's.
func archiveStem(name string) string {
	for _, suf := range archiveSuffixes {
		// EqualFold rather than a lowercase copy: this runs for every
		// file of a megabyte or more.
		if len(name) > len(suf) && strings.EqualFold(name[len(name)-len(suf):], suf) {
			return name[:len(name)-len(suf)]
		}
	}
	return ""
}

// stripCopyNumber removes a trailing " (2)" or "(2)", which browsers add
// to repeated downloads: "bvh (1).zip" was most likely extracted to "bvh".
func stripCopyNumber(s string) string {
	t := strings.TrimRight(s, " ")
	if !strings.HasSuffix(t, ")") {
		return s
	}
	open := strings.LastIndexByte(t, '(')
	if open < 0 || open == len(t)-2 {
		return s
	}
	for _, c := range t[open+1 : len(t)-1] {
		if c < '0' || c > '9' {
			return s
		}
	}
	return strings.TrimRight(t[:open], " ")
}

// sequenceKey returns the name with every run of digits replaced by '#'
// and ASCII letters lowercased, and whether there was a run. Files of one
// folder with the same key form a numbered sequence: frame_0001.png and
// frame_0002.png are "frame_#.png", app.log.1 and app.log.2 "app.log.#".
// A compression suffix after a log name is dropped, so that rotated logs
// that were compressed (app.log.2.gz) join the plain ones.
func sequenceKey(name string, buf []byte) ([]byte, bool) {
	key := buf[:0]
	runs := 0
	inRun := false
	for i := range len(name) {
		c := name[i]
		switch {
		case '0' <= c && c <= '9':
			if !inRun {
				key = append(key, '#')
				runs++
				inRun = true
			}
			continue
		case 'A' <= c && c <= 'Z':
			c += 'a' - 'A'
		}
		inRun = false
		key = append(key, c)
	}
	if runs == 0 {
		return key, false
	}
	s := string(key) // small; only for the suffix checks below
	if strings.Contains(s, ".log") || strings.Contains(s, ".out") {
		for _, suf := range []string{".gz", ".bz2", ".xz", ".zst", ".zip"} {
			if strings.HasSuffix(s, suf) {
				key = key[:len(key)-len(suf)]
				break
			}
		}
	}
	return key, true
}

// sequencePattern shows a member's name with its digit runs as "*":
// "frame_0001.png" is shown as "frame_*.png".
func sequencePattern(name string) string {
	var b strings.Builder
	inRun := false
	for i := range len(name) {
		c := name[i]
		if '0' <= c && c <= '9' {
			if !inRun {
				b.WriteByte('*')
				inRun = true
			}
			continue
		}
		inRun = false
		b.WriteByte(c)
	}
	return b.String()
}

// versionKind says how a folder name marks a version or a copy.
type versionKind int

const (
	versionNone versionKind = iota
	// versionNumber: a version number or year ("v2", "1.2.3", "app-2023").
	// Weak evidence: Photos/2021 and Photos/2022 are not versions of each
	// other, so such siblings must also share most of their contents' names.
	versionNumber
	// versionCopy: a copy or backup marker ("old", "backup", "X - Copy",
	// "copy of X", "X (2)"). Strong evidence.
	versionCopy
)

// versionBase splits a folder name into the name of what it is a version
// or copy of (lowercase, "" for a bare version such as "v2"), and how it
// marks the version.
func versionBase(name string) (string, versionKind) {
	s := strings.ToLower(strings.TrimSpace(name))
	if s == "" {
		return "", versionNone
	}
	if bareCopyName(s) {
		return "", versionCopy
	}
	if isVersionNumber(s) {
		// A bare number is a version only as "v2" or "1.2": plain numbers
		// and years name chapters, months and photo folders far more often.
		if strings.HasPrefix(s, "v") || strings.Contains(s, ".") {
			return "", versionNumber
		}
		return "", versionNone
	}
	for _, p := range []string{"copy of ", "backup of ", "old_", "old-", "old ", "backup_", "backup-", "backup "} {
		if rest, ok := strings.CutPrefix(s, p); ok && rest != "" {
			return trimSeparators(rest), versionCopy
		}
	}
	if t := stripCopyNumber(s); t != s && t != "" {
		base, _ := versionBase(t)
		if base == "" {
			base = trimSeparators(t)
		}
		return base, versionCopy
	}
	for _, word := range []string{"copy", "old", "bak", "backup", "orig", "kopie"} {
		for _, sep := range []string{" - ", " ", "_", "-", "."} {
			if rest, ok := strings.CutSuffix(s, sep+word); ok && rest != "" {
				return trimSeparators(rest), versionCopy
			}
		}
	}
	// A version number after a separator other than '.' (a dot would cut
	// "file.2" style names apart): "python-3.11.4", "app v2", "site_2023".
	// Not a bit width ("x86_64", "lib_32") nor a runtime variant
	// ("cuda_v12" beside "cuda_v13", which a program needs both of).
	if i := strings.LastIndexAny(s, " _-"); i > 0 && i < len(s)-1 && isVersionNumber(s[i+1:]) {
		base, num := trimSeparators(s[:i]), s[i+1:]
		if num == "32" || num == "64" || runtimeVariants[base] {
			return "", versionNone
		}
		return base, versionNumber
	}
	return "", versionNone
}

// bareCopyName reports whether the lowercase folder name s only says that
// it is an old copy of something, without saying of what ("old",
// "backup"). Such folders are of anything: siblings of that kind are not
// copies of each other unless their contents say so.
func bareCopyName(s string) bool {
	switch s {
	case "old", "backup", "backups", "bak", "copy", "previous", "archive-old":
		return true
	}
	return false
}

// runtimeVariants are names that a numbered suffix makes a build for one
// kind of hardware or API rather than a version: a program ships
// cuda_v12 and cuda_v13 side by side and picks one at run time.
var runtimeVariants = map[string]bool{
	"cuda": true, "cu": true, "cudnn": true, "cublas": true, "rocm": true, "hip": true, "vulkan": true,
	"metal": true, "opencl": true, "sycl": true, "directml": true, "dml": true, "cpu": true, "gpu": true,
	"avx": true, "avx2": true, "avx512": true, "sm": true, "gfx": true, "arch": true, "x86": true,
	"x64": true, "arm": true, "arm64": true,
}

// isVersionNumber reports whether s looks like v1, 2, 1.2.3 or 2023.
func isVersionNumber(s string) bool {
	s = strings.TrimPrefix(s, "v")
	if s == "" || len(s) > 24 {
		return false
	}
	digits := false
	for i := range len(s) {
		c := s[i]
		switch {
		case '0' <= c && c <= '9':
			digits = true
		case c == '.' && digits && i < len(s)-1:
			digits = false // a dot must be followed by more digits
		default:
			return false
		}
	}
	return digits
}

func trimSeparators(s string) string { return strings.Trim(s, " ._-") }

// logExt reports whether a file name is a log's by its extension: .log,
// .out, .err, or a rotated log such as app.log.3.
func logExt(name string) bool {
	lower := strings.ToLower(name)
	for _, ext := range []string{".log", ".out", ".err"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	_, rest, ok := strings.CutLast(lower, ".log.")
	if !ok {
		return false
	}
	rest = strings.TrimSuffix(rest, ".gz")
	return rest != "" && strings.Trim(rest, "0123456789") == ""
}

// rotatedLog reports whether a log file name has a rotation suffix
// (app.log.1, app.log.3.gz): the program writes to a newer file.
func rotatedLog(name string) bool {
	lower := strings.ToLower(name)
	for _, suf := range []string{".gz", ".bz2", ".xz", ".zst", ".zip"} {
		lower = strings.TrimSuffix(lower, suf)
	}
	for _, ext := range []string{".log.", ".out.", ".err."} {
		if _, rest, ok := strings.CutLast(lower, ext); ok && rest != "" && strings.Trim(rest, "0123456789") == "" {
			return true
		}
	}
	return false
}

// appManagedDisk returns the app that runs the WSL distribution whose disk
// is at path (Docker Desktop keeps its own distributions under
// Docker\wsl), or "" for an ordinary distribution.
func appManagedDisk(path string) string {
	lower := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	switch {
	case strings.Contains(lower, "/docker/wsl/") || strings.Contains(lower, "/docker desktop/"):
		return "Docker Desktop"
	case strings.Contains(lower, "/rancher-desktop/"):
		return "Rancher Desktop"
	case strings.Contains(lower, "/containers/podman/") || strings.Contains(lower, "/podman-machine"):
		return "Podman"
	}
	return ""
}

// logFolder reports whether a folder name says it holds logs.
func logFolder(name string) bool {
	lower := strings.ToLower(name)
	switch lower {
	case "log", "logs", "logfiles", "logging", "journal", "diagnostics":
		return true
	}
	return strings.HasSuffix(lower, "logs") || strings.HasSuffix(lower, "_log") || strings.HasSuffix(lower, "-log")
}

// noCompress are extensions of files NTFS compression must not be
// suggested for: virtual disks (Hyper-V refuses compressed ones, and they
// fragment badly) and databases, which are written in place all the time.
var noCompress = map[string]bool{
	".vhd": true, ".vhdx": true, ".avhdx": true, ".vmdk": true, ".vdi": true, ".qcow2": true, ".img": true,
	".db": true, ".sqlite": true, ".sqlite3": true, ".mdf": true, ".ldf": true, ".ndf": true, ".edb": true,
	".pst": true, ".ost": true, ".accdb": true, ".mdb": true, ".ibd": true, ".wal": true,
}

// compressible are extensions of formats that NTFS compression shrinks
// well: plain text and uncompressed media. Formats that are compressed
// already (zip, jpg, mp4, ...) gain nothing.
var compressible = map[string]bool{
	".log": true, ".txt": true, ".csv": true, ".tsv": true, ".json": true, ".ndjson": true, ".jsonl": true,
	".xml": true, ".sql": true, ".bmp": true, ".wav": true, ".tif": true, ".tiff": true, ".svg": true,
	".html": true, ".htm": true, ".out": true, ".bvh": true, ".obj": true, ".ply": true, ".pdb": true,
}
