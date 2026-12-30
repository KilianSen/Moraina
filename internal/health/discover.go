package health

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"moraina/internal/drive"
)

// Disk is a physical device and the volumes on it.
type Disk struct {
	Device
	// Volumes are the drives or mount points that lie on it.
	Volumes []string
}

// Discover finds the physical devices the given volumes (drive letters or
// mount points) lie on, through package drive: each device once, with the
// volumes on it, in the order first seen. Volumes whose device is unknown
// are left out, and so are volumes whose lookup does not return within
// LookupTimeout (see Lookups).
//
// A volume on several disks (Linux md RAID, LVM across disks, a Storage
// Spaces virtual disk on Windows) gives each of its disks, marked with
// Member, so that they are read on their own; a Storage Spaces virtual
// disk stays listed too.
func Discover(paths []string) []Disk {
	return expandMembers(discover(paths, lookups.Of), platformMembers)
}

// expandMembers replaces each disk that lies on several disks by those
// disks (drive.Info.Members, as found on Linux), and adds after a disk the
// members members finds for it (Storage Spaces), each device once.
func expandMembers(disks []Disk, members func(Disk) []Disk) []Disk {
	out := make([]Disk, 0, len(disks))
	index := map[string]int{}
	add := func(d Disk) {
		key := strings.ToLower(d.Path)
		if i, ok := index[key]; ok {
			for _, v := range d.Volumes {
				if !slices.Contains(out[i].Volumes, v) {
					out[i].Volumes = append(out[i].Volumes, v)
				}
			}
			return
		}
		index[key] = len(out)
		out = append(out, d)
	}
	for i := range disks {
		d := disks[i]
		if len(d.Info.Members) > 1 {
			for j := range d.Info.Members {
				m := &d.Info.Members[j]
				if m.Device == "" || skipDevice(m.Device) {
					continue
				}
				add(Disk{Device{Path: m.Device, Info: *m, Member: d.Info.Array}, slices.Clone(d.Volumes)})
			}
			continue
		}
		var extra []Disk
		if members != nil {
			extra = members(d)
		}
		if len(extra) > 0 {
			d.Member = extra[0].Member
		}
		add(d)
		for j := range extra {
			if extra[j].Volumes == nil {
				extra[j].Volumes = slices.Clone(d.Volumes)
			}
			add(extra[j])
		}
	}
	return out
}

// LookupTimeout bounds finding the device of one volume.
const LookupTimeout = 8 * time.Second

// discoverParallel is how many volumes are looked up at a time.
const discoverParallel = 4

// lookups guards drive.Of for Discover.
var lookups = Lookups{of: drive.Of, timeout: LookupTimeout}

// errLookupStuck is the error of a lookup given up on.
var errLookupStuck = errors.New("finding the drive did not finish in time")

// Lookups runs drive.Of per path at most once at a time and gives up on
// one after a timeout: finding a volume's device can hang (diskutil on a
// stuck disk, a storage query on a hung USB bridge). A lookup given up on
// is left running; until it returns, the path is skipped at once rather
// than asked again, and callers asking for a path whose lookup is under
// way share its answer.
type Lookups struct {
	of      func(string) (drive.Info, error)
	timeout time.Duration

	mu      sync.Mutex
	pending map[string]*lookup
}

type lookup struct {
	started time.Time
	done    chan struct{}
	info    drive.Info
	err     error
}

// Of returns drive.Of(path), or errLookupStuck if it does not return in
// time or an earlier lookup of path is still stuck.
func (l *Lookups) Of(path string) (drive.Info, error) {
	key := path
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		key = strings.ToLower(key)
	}
	l.mu.Lock()
	c, ok := l.pending[key]
	if ok && time.Since(c.started) >= l.timeout {
		l.mu.Unlock()
		return drive.Info{}, errLookupStuck
	}
	if !ok {
		c = &lookup{started: time.Now(), done: make(chan struct{})}
		if l.pending == nil {
			l.pending = map[string]*lookup{}
		}
		l.pending[key] = c
		go func() {
			c.info, c.err = l.of(path)
			l.mu.Lock()
			delete(l.pending, key)
			l.mu.Unlock()
			close(c.done)
		}()
	}
	l.mu.Unlock()
	t := time.NewTimer(l.timeout - time.Since(c.started))
	defer t.Stop()
	select {
	case <-c.done:
		return c.info, c.err
	case <-t.C:
		return drive.Info{}, errLookupStuck
	}
}

func discover(paths []string, of func(string) (drive.Info, error)) []Disk {
	// The paths are looked up a few at a time, so that a stuck lookup
	// does not hold up the others for its timeout each.
	type result struct {
		info drive.Info
		err  error
	}
	results := make([]result, len(paths))
	sem := make(chan struct{}, discoverParallel)
	var wg sync.WaitGroup
	for i, p := range paths {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			info, err := of(p)
			results[i] = result{info, err}
		})
	}
	wg.Wait()
	var out []Disk
	index := map[string]int{}
	for i, p := range paths {
		info, err := results[i].info, results[i].err
		if err != nil || info.Device == "" || skipDevice(info.Device) {
			continue
		}
		key := info.Device
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			key = strings.ToLower(key)
		}
		if i, ok := index[key]; ok {
			if !slices.Contains(out[i].Volumes, p) {
				out[i].Volumes = append(out[i].Volumes, p)
			}
			continue
		}
		index[key] = len(out)
		out = append(out, Disk{Device{Path: info.Device, Info: info}, []string{p}})
	}
	return out
}

// skipDevice leaves out devices that are no drive: loop devices (snaps,
// mounted images) and RAM disks.
func skipDevice(dev string) bool {
	for _, p := range []string{"/dev/loop", "/dev/ram", "/dev/zram"} {
		if strings.HasPrefix(dev, p) {
			return true
		}
	}
	return false
}
