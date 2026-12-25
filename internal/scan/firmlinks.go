package scan

import (
	"bufio"
	"io"
	"os"
	"path"
	"runtime"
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
// contents live on the data volume. The scan descends into them, so the
// data behind them is counted where users look for it.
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
// The two volumes form an APFS volume group, and stat reports the same
// device for files on either of them (the volfs ID in /.vol/<dev>/<ino> is
// shared too; only the inode ranges differ). So the data volume cannot be
// told apart from "/" by its device: it is recognised as the folder at
// dataVolume that is a mount point. Should a macOS version report a device
// of its own for the data volume, that device is returned as dataDev and
// counts as the same filesystem as "/", so that a one-filesystem scan still
// descends into the firmlinks.
//
// The returned map is keyed by the data volume path of each firmlink target,
// with the firmlink path as value. If the firmlinks file cannot be read,
// the whole data volume mount point is skipped instead (value ""), which
// still counts nothing twice and keeps everything behind the firmlinks.
//
// A scan that starts below the data volume's mount point or inside a
// firmlink (/Users, /Applications, ...) keeps none of the firmlinks (see
// firmlinksUnder): it reaches every folder by one path only.
func macDataVolume(rootDev uint64) (dataDev uint64, firmlinks map[string]string) {
	if runtime.GOOS != "darwin" {
		return 0, nil
	}
	return dataVolumeOf(hostMacFS, rootDev)
}

// macFS is what dataVolumeOf asks of the filesystem, so that tests can
// stand in for a Mac.
type macFS struct {
	lstat      func(path string) (dev uint64, dir bool, err error)
	mountPoint func(path string) bool        // whether a volume is mounted at path
	firmlinks  func() (io.ReadCloser, error) // opens firmlinksFile
}

var hostMacFS = macFS{
	lstat: func(path string) (uint64, bool, error) {
		fi, err := os.Lstat(path)
		if err != nil {
			return 0, false, err
		}
		return devOf(fi), fi.IsDir(), nil
	},
	mountPoint: isMountPoint,
	firmlinks:  func() (io.ReadCloser, error) { return os.Open(firmlinksFile) },
}

// dataVolumeOf is macDataVolume on the filesystem fsys.
func dataVolumeOf(fsys macFS, rootDev uint64) (dataDev uint64, firmlinks map[string]string) {
	sysDev, _, err := fsys.lstat("/")
	if err != nil || sysDev != rootDev {
		return 0, nil // not on the system volume (nor its volume group)
	}
	dev, dir, err := fsys.lstat(dataVolume)
	if err != nil || !dir {
		return 0, nil // before Catalina: one volume, no firmlinks
	}
	switch {
	case dev != rootDev:
		dataDev = dev
	case !fsys.mountPoint(dataVolume):
		return 0, nil // a folder of that name, but no volume mounted there
	}
	return dataDev, readFirmlinks(fsys.firmlinks)
}

// readFirmlinks reads firmlinksFile; see macDataVolume for what it returns.
func readFirmlinks(open func() (io.ReadCloser, error)) map[string]string {
	f, err := open()
	if err != nil {
		return map[string]string{dataVolume: ""}
	}
	defer func() { _ = f.Close() }()
	links, err := parseFirmlinks(f)
	if err != nil || len(links) == 0 {
		return map[string]string{dataVolume: ""}
	}
	return links
}

// parseFirmlinks parses the lines of firmlinksFile: the firmlink's path on
// "/" and its target, relative to the data volume. They are separated by a
// tab; other whitespace and further fields are tolerated, and so is a
// target given as an absolute path on the data volume.
func parseFirmlinks(r io.Reader) (map[string]string, error) {
	links := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var fields []string
		if strings.Contains(line, "\t") {
			for f := range strings.SplitSeq(line, "\t") {
				if f = strings.TrimSpace(f); f != "" {
					fields = append(fields, f)
				}
			}
		} else {
			fields = strings.Fields(line)
		}
		if len(fields) < 2 {
			continue
		}
		source, target := fields[0], fields[1]
		if rest, ok := strings.CutPrefix(target, dataVolume+"/"); ok {
			target = rest
		}
		target = strings.Trim(target, "/")
		if !strings.HasPrefix(source, "/") || target == "" {
			continue
		}
		links[path.Join(dataVolume, target)] = path.Clean(source)
	}
	return links, sc.Err()
}
