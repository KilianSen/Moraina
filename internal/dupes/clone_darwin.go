package dupes

import (
	"os"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// getattrlist(2) request values, from sys/attr.h.
const (
	attrBitMapCount      = 5
	attrCmnReturnedAttrs = 0x80000000
	fsoptAttrCmnExtended = 0x00000020
)

// attrlist is struct attrlist as six 32-bit words: bitmapcount (16 bits,
// then 16 reserved), commonattr, volattr, dirattr, fileattr, forkattr.
type attrlist [6]uint32

var fgetattrlist = sync.OnceValue(func() func(fd int, list *attrlist, buf unsafe.Pointer, size uintptr, options uint64) int32 {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil
	}
	var fn func(fd int, list *attrlist, buf unsafe.Pointer, size uintptr, options uint64) int32
	purego.RegisterLibFunc(&fn, lib, "fgetattrlist")
	return fn
})

// cloneOf asks APFS for the file's clone ID and whether it shares blocks.
func cloneOf(f *os.File) cloneInfo {
	fn := fgetattrlist()
	if fn == nil {
		return cloneInfo{}
	}
	list := attrlist{attrBitMapCount, attrCmnReturnedAttrs, 0, 0, 0, attrCmnExtCloneID | attrCmnExtExtFlags}
	var buf [attrReplySize]byte
	if fn(int(f.Fd()), &list, unsafe.Pointer(&buf[0]), uintptr(len(buf)), fsoptAttrCmnExtended) != 0 { //nolint:gosec // G103: buf is the reply buffer, its size passed along
		return cloneInfo{}
	}
	return parseCloneReply(buf[:])
}
