package scan

import (
	"errors"
	"io"
	"io/fs"
	"maps"
	"strings"
	"testing"
)

// fakeMac stands in for a Mac's filesystem in dataVolumeOf.
type fakeMac struct {
	devs      map[string]uint64 // lstat devices of existing folders
	mounts    map[string]bool
	firmlinks string // contents of firmlinksFile; "" = missing
}

func (f fakeMac) fs() macFS {
	return macFS{
		lstat: func(p string) (uint64, bool, error) {
			dev, ok := f.devs[p]
			if !ok {
				return 0, false, fs.ErrNotExist
			}
			return dev, true, nil
		},
		mountPoint: func(p string) bool { return f.mounts[p] },
		firmlinks: func() (io.ReadCloser, error) {
			if f.firmlinks == "" {
				return nil, fs.ErrNotExist
			}
			return io.NopCloser(strings.NewReader(f.firmlinks)), nil
		},
	}
}

const sampleFirmlinks = "/AppleInternal\tAppleInternal\n/Applications\tApplications\n/Library\tLibrary\n" +
	"/System/Library/Caches\tSystem/Library/Caches\n/Users\tUsers\n/Volumes\tVolumes\n/private\tprivate\n/usr/local\tusr/local\n"

func TestDataVolumeSharedDevice(t *testing.T) {
	// The system and data volumes of an APFS volume group report the same
	// device: the data volume is known by its mount point.
	mac := fakeMac{
		devs:      map[string]uint64{"/": 16777233, dataVolume: 16777233},
		mounts:    map[string]bool{"/": true, dataVolume: true},
		firmlinks: sampleFirmlinks,
	}
	dev, links := dataVolumeOf(mac.fs(), 16777233)
	if dev != 0 {
		t.Fatalf("dataDev = %d, want 0: the same device as / needs no exception", dev)
	}
	if links["/System/Volumes/Data/Users"] != "/Users" || links["/System/Volumes/Data/usr/local"] != "/usr/local" ||
		links["/System/Volumes/Data/System/Library/Caches"] != "/System/Library/Caches" || len(links) != 8 {
		t.Fatalf("firmlinks = %v", links)
	}
}

func TestDataVolumeOwnDevice(t *testing.T) {
	mac := fakeMac{devs: map[string]uint64{"/": 1, dataVolume: 2}, firmlinks: sampleFirmlinks}
	dev, links := dataVolumeOf(mac.fs(), 1)
	if dev != 2 || links["/System/Volumes/Data/Applications"] != "/Applications" {
		t.Fatalf("dataDev = %d, firmlinks = %v", dev, links)
	}
}

func TestDataVolumeNone(t *testing.T) {
	for name, c := range map[string]struct {
		mac     fakeMac
		rootDev uint64
	}{
		"other volume":        {fakeMac{devs: map[string]uint64{"/": 1, dataVolume: 1}, mounts: map[string]bool{dataVolume: true}}, 5},
		"before Catalina":     {fakeMac{devs: map[string]uint64{"/": 1}}, 1},
		"folder, not a mount": {fakeMac{devs: map[string]uint64{"/": 1, dataVolume: 1}}, 1},
	} {
		if dev, links := dataVolumeOf(c.mac.fs(), c.rootDev); dev != 0 || links != nil {
			t.Errorf("%s: dataDev = %d, firmlinks = %v, want none", name, dev, links)
		}
	}
}

func TestDataVolumeNoFirmlinksFile(t *testing.T) {
	mac := fakeMac{devs: map[string]uint64{"/": 1, dataVolume: 1}, mounts: map[string]bool{dataVolume: true}}
	_, links := dataVolumeOf(mac.fs(), 1)
	if want := map[string]string{dataVolume: ""}; !maps.Equal(links, want) {
		t.Fatalf("firmlinks = %v, want the whole data volume skipped", links)
	}
}

func TestParseFirmlinks(t *testing.T) {
	in := "# comment\n\n/Users\tUsers\n/opt  opt\n/Library\t/System/Volumes/Data/Library\n" +
		"/usr/local\tusr/local/\textra\nbroken\n\tno-source\nrelative\ttarget\n"
	got, err := parseFirmlinks(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"/System/Volumes/Data/Users":     "/Users",
		"/System/Volumes/Data/opt":       "/opt",
		"/System/Volumes/Data/Library":   "/Library",
		"/System/Volumes/Data/usr/local": "/usr/local",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestReadFirmlinksEmpty(t *testing.T) {
	open := func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("junk\n")), nil }
	if got := readFirmlinks(open); !maps.Equal(got, map[string]string{dataVolume: ""}) {
		t.Fatalf("got %v", got)
	}
	failing := func() (io.ReadCloser, error) { return nil, errors.New("denied") }
	if got := readFirmlinks(failing); !maps.Equal(got, map[string]string{dataVolume: ""}) {
		t.Fatalf("got %v", got)
	}
}
