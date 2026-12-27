package health

import "errors"

// ATA registers and answers shared by the Windows ATA pass-through and
// SAT (see sat.go).

// ATA commands.
const (
	ataCmdSMART          = 0xB0
	ataCmdCheckPowerMode = 0xE5
)

// ataStandby reads CHECK POWER MODE's answer (the sector count register):
// 00h standby (or standby_z), 01h standby_y; 80h, 81h, 82h, 83h idle;
// FFh active or idle; 40h, 41h are NV cache states of a spun-down disk.
func ataStandby(count byte) bool {
	switch count {
	case 0x00, 0x01, 0x40, 0x41:
		return true
	}
	return false
}

// powerModeSeed is what CHECK POWER MODE's sector count register is sent
// with: not a valid answer, so a driver that hands the input back
// unchanged (some RAID, RST and bridge drivers do) is not read as a mode.
// Sending 00h would make such an echo read as "standby".
const powerModeSeed = 0x5A

// errNoRegisters: the driver completed the pass-through without giving
// back the drive's registers (smartmontools: "ATA output registers
// missing"), so what is in them says nothing about the drive.
var errNoRegisters = errors.New("the driver did not return the drive's registers")

// registersReturned tells whether the task file looks like the drive's
// answer: the status register (tf[6]) has DRDY set and BSY clear. A
// status of 0, or the command byte handed back unchanged (B0h for SMART
// has no DRDY), means the registers never came back.
func registersReturned(tf [8]byte, command byte) bool {
	status := tf[6]
	return status&0x40 != 0 && status&0x80 == 0 && status != command
}

// smartStatusOf reads SMART RETURN STATUS's answer from the task file.
// The command is sent with 4Fh/C2h in LBA mid and high, the "passed"
// answer itself, so it is trusted only with the status register showing
// the drive wrote the registers back.
func smartStatusOf(tf [8]byte) (bool, error) {
	if !registersReturned(tf, ataCmdSMART) {
		return false, errNoRegisters
	}
	switch {
	case tf[3] == 0x4F && tf[4] == 0xC2:
		return true, nil
	case tf[3] == 0xF4 && tf[4] == 0x2C:
		return false, nil
	}
	return false, errors.New("no SMART status in the reply")
}
