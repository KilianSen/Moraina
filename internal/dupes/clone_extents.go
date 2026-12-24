//go:build linux || windows

package dupes

import (
	"encoding/binary"
	"hash/fnv"
)

// extentKey hashes a file's physical extents (offset and length pairs)
// into a clone key, never 0.
type extentKey struct {
	h interface {
		Write([]byte) (int, error)
		Sum64() uint64
	}
	n int
}

func newExtentKey() *extentKey { return &extentKey{h: fnv.New64a()} }

func (k *extentKey) add(offset, length uint64) {
	var b [16]byte
	binary.LittleEndian.PutUint64(b[0:], offset)
	binary.LittleEndian.PutUint64(b[8:], length)
	_, _ = k.h.Write(b[:])
	k.n++
}

// sum returns the key, 0 when no extent was added.
func (k *extentKey) sum() uint64 {
	if k.n == 0 {
		return 0
	}
	return k.h.Sum64() | 1
}
