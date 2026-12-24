package health

import (
	"errors"
	"testing"

	"diskvis/internal/drive"
)

func TestDiscover(t *testing.T) {
	devs := map[string]string{"/": "/dev/nvme0n1", "/home": "/dev/nvme0n1", "/data": "/dev/sda", "/net": "", "/snap/x": "/dev/loop3"}
	of := func(p string) (drive.Info, error) {
		if p == "/broken" {
			return drive.Info{}, errors.New("no")
		}
		return drive.Info{Device: devs[p], Kind: drive.KindSSD}, nil
	}
	got := discover([]string{"/", "/data", "/home", "/net", "/broken", "/home", "/snap/x"}, of)
	if len(got) != 2 || got[0].Path != "/dev/nvme0n1" || len(got[0].Volumes) != 2 || got[0].Volumes[1] != "/home" ||
		got[1].Path != "/dev/sda" || got[1].Info.Kind != drive.KindSSD {
		t.Errorf("got %+v", got)
	}
}
