package health

import (
	"context"
	"testing"

	"diskvis/internal/drive"
)

func TestIsVirtual(t *testing.T) {
	for _, c := range []struct {
		dev  Device
		want bool
	}{
		{Device{Path: "/dev/sdb", Info: drive.Info{Bus: "Virtual"}}, true},
		{Device{Path: "/dev/loop0"}, true},
		{Device{Path: `\\.\PhysicalDrive1`, Info: drive.Info{Model: "Msft Virtual Disk"}}, true},
		{Device{Path: `\\.\PhysicalDrive0`, Info: drive.Info{Bus: "SAS", Model: "Samsung SSD 870 EVO 1TB"}}, false},
		{Device{Path: "/dev/nvme0n1", Info: drive.Info{Bus: "NVMe"}}, false},
	} {
		if got := IsVirtual(c.dev); got != c.want {
			t.Errorf("IsVirtual(%+v) = %v", c.dev, got)
		}
	}
}

func TestReadVirtual(t *testing.T) {
	h := Read(context.Background(), Device{Path: "/dev/loop7", Info: drive.Info{Model: "loop"}}, "/nonexistent/smartctl")
	if !h.Virtual || h.NeedsAdmin || len(h.Notes) != 0 || h.ID == "" || h.Attributes == nil {
		t.Errorf("%+v", h)
	}
}
