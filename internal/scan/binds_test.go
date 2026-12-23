package scan

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"diskvis/internal/volumes"
)

func TestBindPoints(t *testing.T) {
	const table = `22 1 8:2 / / rw - ext4 /dev/sda2 rw
23 22 0:5 / /proc rw - proc proc rw
30 22 8:2 /data/shared /mnt/shared rw - ext4 /dev/sda2 rw
31 22 8:2 / /srv/root rw - ext4 /dev/sda2 rw
40 22 0:40 /@ /btr rw - btrfs /dev/sdb1 rw
41 40 0:40 /@home /btr/home rw - btrfs /dev/sdb1 rw
42 22 0:40 /@home/kim /kim rw - btrfs /dev/sdb1 rw
50 22 8:3 / /mnt/disk rw - ext4 /dev/sda3 rw
51 22 8:2 /data /mnt/over rw - ext4 /dev/sda2 rw
52 22 8:4 / /mnt/over rw - ext4 /dev/sda4 rw
`
	got := bindPoints(volumes.ParseMountInfo(strings.NewReader(table)))
	want := []string{"/kim", "/mnt/shared", "/srv/root"}
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
		t.Errorf("bind points = %v, want %v", keys, want)
	}
}

func TestStopAtBind(t *testing.T) {
	for _, one := range []bool{true, false} {
		s := &Scan{rootDev: 1, binds: map[string]bool{"/mnt/shared": true}, opts: Options{OneFileSystem: one}}
		if !s.stopAt(1, 1, "/mnt/shared") || s.stopAt(1, 1, "/mnt/other") {
			t.Errorf("OneFileSystem %v: a bind mount is crossed, or another folder is not", one)
		}
	}
}
