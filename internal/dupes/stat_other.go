//go:build !windows && !darwin

package dupes

import "syscall"

func dataless(*syscall.Stat_t) bool { return false }

// ctimeOf returns the change time, ns since 1970.
func ctimeOf(st *syscall.Stat_t) int64 { return int64(st.Ctim.Sec)*1e9 + int64(st.Ctim.Nsec) } //nolint:unconvert // int32 on some systems

func devOf(st *syscall.Stat_t) uint64 { return uint64(st.Dev) } //nolint:unconvert // uint32 on some systems
