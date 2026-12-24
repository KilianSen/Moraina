package dupes

import "encoding/binary"

// getattrlist(2) on APFS: ATTR_CMNEXT_CLONEID is the same for files that
// are pure clones of each other; ATTR_CMNEXT_EXT_FLAGS has
// EF_MAY_SHARE_BLOCKS for a file that may share blocks with another (a
// clone, perhaps changed since) and EF_SHARES_ALL_BLOCKS for a full clone.
// Values from sys/attr.h and sys/stat.h.
const (
	attrCmnExtCloneID     = 0x00000100
	attrCmnExtExtFlags    = 0x00000200
	efMayShareBlocks      = 0x00000001
	efSharesAllBlocks     = 0x00000040
	attrReplyCloneID      = 4 + 20     // after the length and the returned attribute_set_t
	attrReplyExtFlags     = 4 + 20 + 8 // each attribute 4-byte aligned, in bit order
	attrReplySize         = 4 + 20 + 8 + 8
	attrReturnedForkattrs = 4 + 16 // attribute_set_t.forkattr in the reply
)

// parseCloneReply reads getattrlist's reply: the length, the attributes
// returned, the clone ID and the extended flags.
func parseCloneReply(b []byte) cloneInfo {
	le := binary.LittleEndian
	if len(b) < attrReplySize || le.Uint32(b[0:]) < attrReplySize {
		return cloneInfo{}
	}
	returned := le.Uint32(b[attrReturnedForkattrs:])
	if returned&attrCmnExtCloneID == 0 || returned&attrCmnExtExtFlags == 0 {
		return cloneInfo{} // not APFS, or too old a macOS
	}
	flags := le.Uint64(b[attrReplyExtFlags:])
	if flags&(efMayShareBlocks|efSharesAllBlocks) == 0 {
		return cloneInfo{} // shares nothing: its clone ID is its own
	}
	return cloneInfo{key: le.Uint64(b[attrReplyCloneID:]) | 1<<63, shares: true}
}
