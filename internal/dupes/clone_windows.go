package dupes

import (
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

// fsctlGetRetrievalPointers is FSCTL_GET_RETRIEVAL_POINTERS.
const fsctlGetRetrievalPointers = 0x00090073

// cloneMaxExtents bounds how many extents are read to tell a clone.
const cloneMaxExtents = 1024

// refsVolumes caches, by volume serial number, whether a volume is ReFS.
var refsVolumes sync.Map

// cloneOf tells block clones apart on ReFS (Dev Drives, where Windows 11
// clones copies by default): clones have their data at the same clusters,
// so the key is made from where the file's extents are. NTFS cannot share
// clusters between files, so it is not asked there.
func cloneOf(f *os.File) cloneInfo {
	h := windows.Handle(f.Fd())
	if !onReFS(h) {
		return cloneInfo{}
	}
	key := newExtentKey()
	out := make([]byte, 16+16*256)
	var vcn int64
	for key.n < cloneMaxExtents {
		var in [8]byte
		binary.LittleEndian.PutUint64(in[:], uint64(vcn))
		var n uint32
		err := windows.DeviceIoControl(h, fsctlGetRetrievalPointers, &in[0], 8, &out[0], uint32(len(out)), &n, nil)
		if err != nil && !errors.Is(err, windows.ERROR_MORE_DATA) {
			if errors.Is(err, windows.ERROR_HANDLE_EOF) {
				break
			}
			return cloneInfo{}
		}
		if n < 16 {
			break
		}
		prev := int64(binary.LittleEndian.Uint64(out[8:]))
		for i := range min(binary.LittleEndian.Uint32(out[0:]), (n-16)/16) {
			e := out[16+16*i:]
			next := int64(binary.LittleEndian.Uint64(e[0:]))
			lcn := int64(binary.LittleEndian.Uint64(e[8:]))
			if lcn >= 0 && next > prev {
				key.add(uint64(lcn), uint64(next-prev))
			}
			prev = next
		}
		if err == nil || prev <= vcn {
			break
		}
		vcn = prev
	}
	return cloneInfo{key: key.sum()}
}

// onReFS reports whether the open file is on a ReFS volume.
func onReFS(h windows.Handle) bool {
	var d windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &d) != nil {
		return false
	}
	if v, ok := refsVolumes.Load(d.VolumeSerialNumber); ok {
		return v.(bool) //nolint:errcheck,forcetypeassert // the map only holds bools
	}
	name := make([]uint16, windows.MAX_PATH+1)
	refs := windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &name[0], uint32(len(name))) == nil &&
		strings.EqualFold(windows.UTF16ToString(name), "ReFS")
	refsVolumes.Store(d.VolumeSerialNumber, refs)
	return refs
}
