package drive

import (
	"context"
	"os/exec"
	"time"
)

// timeout bounds the diskutil call.
const timeout = 5 * time.Second

func query(path string) (Info, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", "-plist", path).Output() //nolint:gosec // G204: a fixed system program; the path is one argument, never parsed by a shell
	if err != nil {
		return Info{Kind: KindUnknown}, err
	}
	return fromPlist(parsePlistDict(out)), nil
}
