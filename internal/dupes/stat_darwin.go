package dupes

import "syscall"

// sfDataless marks an iCloud or other file provider placeholder whose data
// is not on this disk (SF_DATALESS in sys/stat.h).
const sfDataless = 0x40000000

func dataless(st *syscall.Stat_t) bool { return st.Flags&sfDataless != 0 }

// devOf returns the device number, an int32 on macOS.
func devOf(st *syscall.Stat_t) uint64 { return uint64(uint32(st.Dev)) }
