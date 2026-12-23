package scan

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

const (
	// dataVolume is where macOS (since Catalina) mounts the APFS volume that
	// holds user data. "/" itself is a read-only, sealed system volume.
	dataVolume = "/System/Volumes/Data"
	// firmlinksFile lists the firmlinks that join the two volumes, one per
	// line: the path on "/", a tab, and the path relative to dataVolume, e.g.
	// "/Users\tUsers" or "/usr/local\tusr/local".
	firmlinksFile = "/usr/share/firmlinks"
)

// macDataVolume makes a scan of the system volume (e.g. of "/") include the
// data volume exactly once. It cannot be tested on other systems, so the
// reasoning is spelled out here.
//
// Firmlinks such as /Users and /Applications are directories on "/" whose
// contents live on the data volume; stat reports the data volume's device
// for them. A one-filesystem scan would stop there and miss nearly all user
// data. So the data volume's device counts as the same filesystem, and the
// scan descends into the firmlinks.
//
// The data volume is also reachable at its mount point, /System/Volumes/Data,
// where everything behind a firmlink appears a second time (both
// /Users/x and /System/Volumes/Data/Users/x). Inside it, the directories
// that are firmlink targets are therefore not descended into and are shown
// as links to the firmlink path, which is where they are counted. What is
// left there is data that no firmlink exposes (e.g. .Spotlight-V100,
// .DocumentRevisions-V100, root-level folders made via synthetic.conf), so
// it is counted once, under /System/Volumes/Data.
//
// The returned map is keyed by the data volume path of each firmlink target,
// with the firmlink path as value. If the firmlinks file cannot be read,
// the whole data volume mount point is skipped instead (value ""), which
// still counts nothing twice and keeps everything behind the firmlinks.
//
// Scans that start on the data volume itself (/Users, /Applications, ...)
// need none of this: the root device is the data volume, and firmlinks are
// not visible from there.
func macDataVolume(rootDev uint64) (dataDev uint64, firmlinks map[string]string) {
	sys, err := os.Lstat("/")
	if err != nil || devOf(sys) != rootDev {
		return 0, nil // not on the system volume
	}
	data, err := os.Lstat(dataVolume)
	if err != nil || devOf(data) == rootDev {
		return 0, nil // before Catalina: one volume, no firmlinks
	}
	return devOf(data), readFirmlinks()
}

func readFirmlinks() map[string]string {
	f, err := os.Open(firmlinksFile)
	if err != nil {
		return map[string]string{dataVolume: ""}
	}
	defer func() { _ = f.Close() }()
	links := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		source, target, ok := strings.Cut(sc.Text(), "\t")
		source, target = strings.TrimSpace(source), strings.Trim(strings.TrimSpace(target), "/")
		if !ok || !strings.HasPrefix(source, "/") || target == "" {
			continue
		}
		links[filepath.Join(dataVolume, target)] = source
	}
	if sc.Err() != nil || len(links) == 0 {
		return map[string]string{dataVolume: ""}
	}
	return links
}
