package drive

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// timeout bounds the diskutil call.
const timeout = 5 * time.Second

func query(path string) (Info, error) {
	d, err := diskutilInfo(path)
	if err != nil {
		return Info{Kind: KindUnknown}, err
	}
	info := fromPlist(d)
	if parent := modelFrom(info, d); parent != "" {
		if p, err := diskutilInfo(parent); err == nil {
			info.Model = strings.TrimSpace(p["MediaName"])
		}
	}
	return info, nil
}

// diskutilInfo returns diskutil's information on path (a mount point or a
// BSD disk), read with parsePlistDict.
func diskutilInfo(path string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", "-plist", path).Output() //nolint:gosec // G204: a fixed system program; the path is one argument, never parsed by a shell
	if err != nil {
		return nil, err
	}
	return parsePlistDict(out), nil
}
