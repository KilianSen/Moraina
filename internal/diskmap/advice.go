package diskmap

import (
	"fmt"
	"strings"

	"moraina/internal/drive"
)

// Moraina does not defragment: Advise says what the platform's own tools
// would do about a volume, and whether to bother. The rules follow what
// the OS vendors and filesystem authors advise:
//   - SSDs are never defragmented (no seek penalty, and it wears the
//     flash); what they need is TRIM, which is checked instead.
//   - Hard disks are worth defragmenting above about 10% (the threshold
//     Windows' Optimize Drives uses), with the OS's own tool, which moves
//     data through the filesystem and is safe on a live system.
//   - Copy-on-write filesystems (APFS, ZFS) have no defragmenter, and
//     defragmenting Btrfs unshares reflinked and snapshotted data.

// Advice levels.
const (
	LevelOK   = "ok"   // nothing to do
	LevelInfo = "info" // worth knowing
	LevelWarn = "warn" // worth doing something about
)

// Fragmentation thresholds, as a share of the mapped bytes in fragmented
// files.
const (
	fragNoticeable = 5.0
	fragHigh       = 10.0
)

// Advice is one recommendation.
type Advice struct {
	Level string `json:"level"`
	Title string `json:"title"`
	Text  string `json:"text"`
	// Command, if any, is what to run, in the platform's shell; Admin says
	// it needs administrator (root) rights.
	Command string `json:"command,omitempty"`
	Admin   bool   `json:"admin,omitempty"`
}

// AdviceInput is what the advice depends on.
type AdviceInput struct {
	OS      string // runtime.GOOS
	FS      string // filesystem name as the OS gives it (NTFS, ext4, apfs)
	Mount   string // drive (C:\) or mount point
	Network bool
	Drive   drive.Info
	// Summary is the analysis, nil when none was run (or none can be).
	Summary *Summary
}

// Advise returns the recommendations for a volume, most important first.
func Advise(in AdviceInput) []Advice {
	fs := strings.ToLower(in.FS)
	switch {
	case in.Network:
		return []Advice{{
			Level: LevelOK, Title: "Network drive",
			Text: "Fragmentation of a network share is the server's business: its own disks and filesystem decide where data goes.",
		}}
	case fs == "apfs" || fs == "zfs":
		return []Advice{{
			Level: LevelOK, Title: "No defragmentation for " + in.FS,
			Text: in.FS + " is a copy-on-write filesystem: every change is written to a new place, and there is no defragmenter for it. Nothing to do.",
		}}
	}
	var out []Advice
	switch in.Drive.Kind {
	case drive.KindSSD:
		out = append(out, Advice{
			Level: LevelOK, Title: "Solid state drive: don't defragment",
			Text: "An SSD reads scattered blocks as fast as contiguous ones, and the drive remaps blocks internally anyway. Defragmenting only wears the flash.",
		})
		out = append(out, trimAdvice(in)...)
	case drive.KindHDD:
		out = append(out, hddAdvice(in, fs)...)
	default:
		out = append(out, Advice{
			Level: LevelInfo, Title: "Drive type unknown",
			Text: "The system did not say whether this is an SSD or a hard disk (common for virtual disks, RAID and some USB enclosures). If it may be an SSD, don't defragment it.",
		})
		if s := in.Summary; s != nil && s.Percent >= fragHigh {
			out = append(out, Advice{
				Level: LevelInfo, Title: fmt.Sprintf("%.0f%% fragmented", s.Percent),
				Text: "That only matters on a hard disk. If this is one, see what the system's tools offer: " + toolName(in.OS, fs) + ".",
			})
		}
	}
	return out
}

func trimAdvice(in AdviceInput) []Advice {
	d := in.Drive
	if d.TrimLayer != "" {
		return []Advice{{
			Level: LevelWarn, Title: "TRIM does not reach the drive",
			Text: "The drive takes TRIM, but " + d.TrimLayer + " between the filesystem and the drive does not pass it on (discards are off). " +
				"For LUKS, open it with discards allowed (the discard option in /etc/crypttab, or cryptsetup refresh --allow-discards); for LVM, check issue_discards in lvm.conf. Encrypted volumes reveal which blocks are free when they pass TRIM: that is why it is off by default.",
		}}
	}
	if d.TrimSupported != nil && !*d.TrimSupported {
		return []Advice{{
			Level: LevelInfo, Title: "The drive reports no TRIM support",
			Text: "Without TRIM the drive does not learn which blocks are free, and slows down as it fills. USB enclosures often hide TRIM: connected directly it may work.",
		}}
	}
	switch in.OS {
	case "windows":
		if d.TrimEnabled != nil && !*d.TrimEnabled {
			return []Advice{{
				Level: LevelWarn, Title: "TRIM is turned off",
				Text:    "Windows does not tell the SSD which blocks are free (DisableDeleteNotify is set). Turn it back on:",
				Command: trimCommand(in.FS), Admin: true,
			}}
		}
		return []Advice{{
			Level: LevelOK, Title: "TRIM is on",
			Text: "Windows sends TRIM as files are deleted, and Optimize Drives re-trims the drive on its schedule.",
		}}
	case "linux":
		return []Advice{{
			Level: LevelInfo, Title: "Make sure TRIM runs",
			Text:    "Most distributions trim weekly through fstrim.timer. Check that it is enabled, or trim now with fstrim -v " + in.Mount + ":",
			Command: "systemctl enable --now fstrim.timer", Admin: true,
		}}
	case "darwin":
		return []Advice{{
			Level: LevelOK, Title: "TRIM",
			Text: "macOS trims Apple SSDs by itself. For a third-party SSD, sudo trimforce enable turns TRIM on, with Apple's warning: it is meant for third-party SSDs only, and a drive that does not handle TRIM correctly can lose or corrupt data. Back up first, and the Mac restarts when it is done.",
		}}
	}
	return nil
}

// trimCommand turns TRIM back on for the filesystem. Windows keeps the
// setting per filesystem: NTFS (which the command assumes when none is
// named, and which FAT and exFAT follow) and ReFS.
func trimCommand(fs string) string {
	if strings.EqualFold(fs, "ReFS") {
		return "fsutil behavior set DisableDeleteNotify ReFS 0"
	}
	return "fsutil behavior set DisableDeleteNotify NTFS 0"
}

func hddAdvice(in AdviceInput, fs string) []Advice {
	s := in.Summary
	var out []Advice
	if s == nil {
		out = append(out, Advice{
			Level: LevelInfo, Title: "Hard disk",
			Text: "Fragmentation slows a hard disk down: the heads must seek between the pieces. Analyze the map to see how fragmented it is.",
		})
	} else {
		out = append(out, fragmentationAdvice(in, fs, s))
	}
	switch {
	case in.OS == "windows" && s != nil && s.Percent >= fragHigh:
		out = append(out, Advice{
			Level: LevelInfo, Title: "Restore points grow when defragmenting",
			Text: "With System Restore on, the shadow copies keep the old place of every block moved, and can grow until Windows deletes old restore points.",
		})
	case fs == "btrfs":
		out = append(out, Advice{
			Level: LevelInfo, Title: "Btrfs: defragmenting unshares data",
			Text: "Defragmenting Btrfs rewrites the extents it moves, which breaks their sharing with snapshots and reflinked copies: space use can grow by as much as was shared.",
		})
	}
	return out
}

// fragmentationAdvice judges the fragmentation of the files mapped: those
// of the scan, which may be one folder of the volume, hence "of the
// scanned files".
func fragmentationAdvice(in AdviceInput, fs string, s *Summary) Advice {
	pct := fmt.Sprintf("%.1f%%", s.Percent)
	switch {
	case s.Percent < fragNoticeable:
		text := "Too little to matter."
		if in.OS == "windows" {
			text += " Windows optimizes hard disks weekly on its own (Optimize Drives)."
		}
		return Advice{Level: LevelOK, Title: pct + " fragmented", Text: "Of the scanned files. " + text}
	case s.Percent < fragHigh:
		return Advice{
			Level: LevelInfo, Title: pct + " fragmented",
			Text: "Of the scanned files: some, but below the 10% at which defragmenting usually pays off. " + scheduleNote(in.OS),
		}
	}
	a := Advice{
		Level: LevelWarn, Title: pct + " fragmented",
		Text: fmt.Sprintf("%d of the %d scanned files are in pieces. Defragmenting with the system's own tool will make them faster to read.", s.Fragmented, s.Files),
	}
	a.Command, a.Admin = defragCommand(in.OS, fs, in.Mount)
	if a.Command == "" {
		a.Level = LevelInfo
		a.Text = fmt.Sprintf("%d of the %d scanned files are in pieces, but %s has no safe defragmenter on this system. ", s.Fragmented, s.Files, in.FS) + noToolNote(fs)
	}
	return a
}

// defragCommand returns the platform's defragmenter for the volume.
func defragCommand(goos, fs, mount string) (string, bool) {
	switch goos {
	case "windows":
		switch fs {
		case "ntfs", "refs", "fat", "fat32", "exfat":
			return "defrag " + cmdQuote(strings.TrimSuffix(mount, `\`)) + " /O /U /V", true
		}
	case "linux":
		switch fs {
		case "ext4": // not ext2 or ext3: e4defrag needs extents
			return "e4defrag " + shellQuote(mount), true
		case "xfs":
			return "xfs_fsr -v " + shellQuote(mount), true
		case "btrfs":
			return "btrfs filesystem defragment -r -v " + shellQuote(mount), true
		}
	}
	return "", false
}

func toolName(goos, fs string) string {
	switch goos {
	case "windows":
		return "Optimize Drives (defrag)"
	case "linux":
		switch fs {
		case "ext4":
			return "e4defrag"
		case "xfs":
			return "xfs_fsr"
		case "btrfs":
			return "btrfs filesystem defragment"
		}
	case "darwin":
		return "none needed: macOS keeps small files together on HFS+ by itself"
	}
	return "the filesystem's own tools"
}

func scheduleNote(goos string) string {
	if goos == "windows" {
		return "Windows' weekly optimization should keep it there."
	}
	return "Check again in a few months."
}

func noToolNote(fs string) string {
	switch fs {
	case "ntfs", "ntfs3", "fuseblk", "vfat", "fat", "exfat":
		return "If the disk is also used with Windows, let Windows defragment it."
	case "hfs", "hfsplus":
		return "macOS keeps frequently used small files together on HFS+ by itself."
	case "ext2", "ext3", "ext2/3/4":
		return "e4defrag works on ext4 only (it needs extents, which ext2 and ext3 lack). Copying the files elsewhere and back writes them in one piece, if it is worth the trouble."
	}
	return "Copying the files elsewhere and back writes them in one piece, if it is worth the trouble."
}

// cmdQuote quotes a path for cmd.exe and PowerShell unless it is a bare
// drive letter: a folder mount point may hold spaces. The trailing
// backslash is gone already (before a closing quote it would escape it).
func cmdQuote(s string) string {
	if len(s) == 2 && s[1] == ':' {
		return s
	}
	return `"` + s + `"`
}

// shellQuote quotes a path for a POSIX shell when it needs it.
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`!*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
