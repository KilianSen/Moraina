//go:build !windows

package health

import "context"

// platformMembers finds no further member disks here: Linux's md and LVM
// members come with drive.Info.Members.
func platformMembers(Disk) []Disk { return nil }

// readPlatform has nothing to add here.
func readPlatform(context.Context, Device, *Health) {}
