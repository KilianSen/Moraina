package health

import "moraina/internal/diskmap"

// What keeps a drive's health from being read, in Health.behind.
const (
	// behindBridge: a USB bridge that did not answer ATA pass-through.
	behindBridge = "usb-bridge"
	// behindRAID: a volume of a RAID controller (Intel RST, a RAID card),
	// whose member drives the OS does not show.
	behindRAID = "raid"
	// behindSpaces: a Storage Spaces virtual disk.
	behindSpaces = "storage-spaces"
	// behindSpacesMembers: a Storage Spaces virtual disk whose member
	// drives were found and are read on their own.
	behindSpacesMembers = "storage-spaces-members"
)

// coverageAdvice explains a drive without health data that sits behind a
// USB bridge, a RAID controller or Storage Spaces; ok is false for other
// drives, and for drives that would be read with administrator rights
// (that advice comes first).
func coverageAdvice(in AdviceInput) (diskmap.Advice, bool) {
	h := in.Health
	if h.HasData() || h.Asleep || h.NotWoken {
		return diskmap.Advice{}, false
	}
	switch {
	case h.behind == behindSpacesMembers:
		return diskmap.Advice{
			Level: LevelOK, Title: "Storage Spaces disk",
			Text: "This disk is a Storage Spaces virtual disk: it has no health data of its own. The physical drives of its pool are listed on their own.",
		}, true
	case h.behind == behindSpaces:
		return diskmap.Advice{
			Level: LevelInfo, Title: "Storage Spaces disk",
			Text: "This disk is a Storage Spaces virtual disk, and the health of the member drives isn't available: Windows did not list them. Settings > System > Storage > Storage Spaces, or Get-PhysicalDisk in PowerShell, shows their state.",
		}, true
	case h.behind == behindRAID && (!h.NeedsAdmin || in.Elevated):
		return diskmap.Advice{
			Level: LevelInfo, Title: "Behind a RAID controller",
			Text: "This drive is attached through a RAID controller (or Intel RST in RAID mode), which did not pass its health data through. If it is a RAID volume, the health of the member drives isn't available through this controller: its own tool (Intel Optane Memory and Storage Management for Intel RST, the RAID card's management software) shows them.",
		}, true
	case h.bridge.IsNVMe() && h.Smartctl == "" && h.SmartctlRefused == "":
		a := smartctlHint(in.OS, "to read it: the enclosure's "+h.bridge.Label()+" bridge passes the drive's health only through its own commands, which smartctl knows")
		a.Title = "Behind a USB-to-NVMe bridge"
		return a, true
	case h.behind == behindBridge:
		return diskmap.Advice{
			Level: LevelInfo, Title: "USB enclosure hides the health data",
			Text: "This USB enclosure (" + h.bridge.Label() + ") doesn't pass health data through. Connected directly (SATA or M.2), or in an enclosure that supports SMART pass-through, the drive can be read.",
		}, true
	}
	return diskmap.Advice{}, false
}
