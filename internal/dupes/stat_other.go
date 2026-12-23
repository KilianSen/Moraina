//go:build !windows && !darwin

package dupes

import "syscall"

func dataless(*syscall.Stat_t) bool { return false }

func devOf(st *syscall.Stat_t) uint64 { return uint64(st.Dev) } //nolint:unconvert // uint32 on some systems
