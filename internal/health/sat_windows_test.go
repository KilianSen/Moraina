package health

import (
	"encoding/binary"
	"testing"
	"unsafe"
)

// SCSI_PASS_THROUGH is 56 bytes on 64-bit Windows (44 on 32-bit), with
// DataBufferOffset at 24, SenseInfoOffset at 32 and Cdb at 36.
func TestSPTLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 && (sptSize != 56 || sptDataOffsetAt != 24 || sptSenseAt != 32 || sptCDBAt != 36) {
		t.Fatalf("64-bit layout: size %d, data offset at %d, sense at %d, cdb at %d", sptSize, sptDataOffsetAt, sptSenseAt, sptCDBAt)
	}
	cdb, _ := satCDB16(satSMARTData)
	buf, err := buildSPT(cdb[:], 512)
	if err != nil {
		t.Fatal(err)
	}
	if len(buf) != sptSize+sptSenseLen+512 || int(binary.LittleEndian.Uint16(buf)) != sptSize ||
		buf[sptCDBLengthAt] != 16 || buf[sptSenseLenAt] != sptSenseLen || buf[sptDataInAt] != scsiIoctlDataIn ||
		binary.LittleEndian.Uint32(buf[sptTransferLenAt:]) != 512 || buf[sptCDBAt] != 0x85 ||
		int(binary.LittleEndian.Uint32(buf[sptSenseAt:])) != sptSize {
		t.Errorf("request % x", buf[:sptSize])
	}
	if _, err := buildSPT(make([]byte, 17), 0); err == nil {
		t.Error("a 17-byte CDB was taken")
	}
	// The reply: status, sense length as the driver set it, the data.
	buf[sptStatusAt] = 2
	buf[sptSenseLenAt] = 200 // more than the buffer: clipped
	buf[sptSize+sptSenseLen] = 0xAB
	data := make([]byte, 512)
	status, sense := parseSPT(buf, data)
	if status != 2 || len(sense) != sptSenseLen || data[0] != 0xAB {
		t.Errorf("reply: %d, %d bytes of sense, data % x", status, len(sense), data[:2])
	}
}

func TestInstanceIDOfInterface(t *testing.T) {
	cases := map[string]string{
		`\\?\usbstor#disk&ven_samsung&prod_portable_ssd_t5&rev_0#1234567890ab&0#{53f56307-b6bf-11d0-94f2-00a0c91efb8b}`: `USBSTOR\DISK&VEN_SAMSUNG&PROD_PORTABLE_SSD_T5&REV_0\1234567890AB&0`,
		`\\?\scsi#disk&ven_nvme&prod_jms583#7&2f0f0f0&0&000000#{53f56307-b6bf-11d0-94f2-00a0c91efb8b}`:                  `SCSI\DISK&VEN_NVME&PROD_JMS583\7&2F0F0F0&0&000000`,
	}
	for in, want := range cases {
		if got, ok := instanceIDOfInterface(in); !ok || got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
	if _, ok := instanceIDOfInterface(`\\?\nothing`); ok {
		t.Error("bad path taken")
	}
	if n, ok := diskNumber(`\\.\PhysicalDrive12`); !ok || n != 12 {
		t.Errorf("disk number %d %v", n, ok)
	}
	for _, p := range []string{`\\.\PhysicalDrive`, `\\.\PhysicalDriveX`, `C:\`, `\\.\PhysicalDrive123456`} {
		if _, ok := diskNumber(p); ok {
			t.Errorf("%s: number taken", p)
		}
	}
}
