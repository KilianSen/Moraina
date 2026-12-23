package volumes

import (
	"bufio"
	"os"
	"strings"
)

// Filesystems worth scanning even though their source is not a /dev node.
var networkFS = map[string]bool{"zfs": true, "nfs": true, "nfs4": true, "cifs": true, "smb3": true, "fuseblk": true, "9p": true, "virtiofs": true}

// List returns the mounted real filesystems from /proc/self/mounts.
func List() []Volume {
	f, err := os.Open("/proc/self/mounts")
	if err != nil {
		return []Volume{statVolume("/", "")}
	}
	defer func() { _ = f.Close() }()
	seen := map[string]bool{}
	var out []Volume
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		src, dir, fsType := fields[0], unescape(fields[1]), fields[2]
		isDevice := strings.HasPrefix(src, "/dev/")
		if fsType == "squashfs" || (!isDevice && !networkFS[fsType]) {
			continue
		}
		if seen[dir] || strings.HasPrefix(dir, "/snap/") || strings.HasPrefix(dir, "/boot/efi") {
			continue
		}
		seen[dir] = true
		out = append(out, statVolume(dir, fsType))
	}
	if len(out) == 0 {
		out = append(out, statVolume("/", ""))
	}
	return out
}

// unescape decodes the octal escapes /proc/mounts uses for spaces and tabs.
func unescape(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}
