package fsutil

import (
	"strings"
)

// maxAliasDepth bounds how many drive aliases DriveAlias follows (a subst
// drive of a folder on another subst drive).
const maxAliasDepth = 4

// DriveAlias returns path with a drive letter that stands for another
// place replaced by that place, "" if path has no such drive letter. On
// Windows that is a subst drive (S: for C:\Users\me) or a network drive
// (Z: for \\server\share); a network drive of an administrative share of
// this computer (\\localhost\C$) is the local drive itself. Rules about
// paths (cleanup rules, system and trash folders) compare both spellings,
// so that a scan or an action through the alias meets the same rules.
// Elsewhere it always returns "".
func DriveAlias(path string) string {
	out := ""
	for range maxAliasDepth {
		next := driveAlias(path)
		if next == "" || strings.EqualFold(next, path) {
			break
		}
		out, path = next, next
	}
	return out
}

// replaceDrive replaces the drive "X:" that path starts with by root.
func replaceDrive(path, root string) string {
	rest := path[2:]
	root = strings.TrimRight(root, `\`)
	if rest == "" || rest[0] != '\\' && rest[0] != '/' {
		rest = `\` + rest
	}
	return root + rest
}

// driveLetter returns the upper-case drive letter path starts with
// ("C:..."), 0 if none.
func driveLetter(path string) byte {
	if len(path) < 2 || path[1] != ':' {
		return 0
	}
	c := path[0] &^ 0x20
	if c < 'A' || c > 'Z' {
		return 0
	}
	return c
}

// dosTarget turns what QueryDosDevice says a drive letter is into the path
// it stands for: "\??\C:\dir" (subst) is C:\dir; a redirector's
// "\Device\LanmanRedirector\;Z:0000000000012345\server\share" (a network
// drive; WebDAV and Remote Desktop drives look alike) is
// \\server\share, or the local drive for an administrative share of this
// computer (host names it). "" for a plain volume (\Device\HarddiskVolume3)
// or anything else.
func dosTarget(target, host string) string {
	if t, ok := strings.CutPrefix(target, `\??\`); ok {
		if driveLetter(t) != 0 || strings.HasPrefix(t, `UNC\`) {
			if u, ok := strings.CutPrefix(t, `UNC\`); ok {
				return localShare(`\\`+u, host)
			}
			return t
		}
		return ""
	}
	if !strings.HasPrefix(target, `\Device\`) {
		return ""
	}
	i := strings.Index(target, `\;`)
	if i < 0 || len(target) < i+4 || target[i+3] != ':' {
		return ""
	}
	rest := target[i+2:]
	j := strings.IndexByte(rest, '\\')
	if j < 0 || j == len(rest)-1 {
		return ""
	}
	return localShare(`\\`+rest[j+1:], host)
}

// localShare returns the UNC path unc on this computer's drive when it
// names an administrative share of it (\\localhost\C$\dir is C:\dir), and
// unc itself otherwise.
func localShare(unc, host string) string {
	parts := strings.SplitN(unc[2:], `\`, 3)
	if len(parts) < 2 {
		return unc
	}
	server, share := parts[0], parts[1]
	local := strings.EqualFold(server, "localhost") || server == "127.0.0.1" ||
		host != "" && strings.EqualFold(server, host)
	if !local || len(share) != 2 || share[1] != '$' || driveLetter(share[:1]+":") == 0 {
		return unc
	}
	out := strings.ToUpper(share[:1]) + `:\`
	if len(parts) == 3 {
		out += parts[2]
	}
	return out
}
