//go:build unix

package owner

import (
	"errors"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

func of(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.ErrUnsupported
	}
	uid := strconv.FormatUint(uint64(st.Uid), 10)
	return names.name(uid, func() string {
		if u, err := user.LookupId(uid); err == nil && u.Username != "" {
			return u.Username
		}
		return uid
	}), nil
}
