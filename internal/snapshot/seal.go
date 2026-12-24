package snapshot

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash"
	"strings"
	"sync/atomic"
)

// Snapshots this installation writes of scans it trusts are sealed: the
// metadata holds an HMAC (Meta.Seal) over the metadata and the records,
// keyed with a random secret that stays in the config folder and is never
// written into a file anyone receives. A file whose seal checks out was
// written here, by this user, and not changed since; a file shared with
// someone and edited by them no longer checks out, so it is not trusted to
// name files on this computer. (The installation ID earlier versions
// recorded for that proved nothing: every saved file carried it.)

// sealKeyFile is the file in the config folder that holds the secret.
const sealKeyFile = "snapshot-key"

// sealKeySize is the size of the secret in bytes.
const sealKeySize = 32

// sealLen is the length of a seal: a hex SHA-256 HMAC.
const sealLen = 2 * sha256.Size

// sealContext starts the sealed message, so that the key is used for
// nothing else.
const sealContext = "Moraina snapshot seal 1\x00"

// sealOff turns sealing and checking seals off (DisableSeal).
var sealOff atomic.Bool

// DisableSeal stops this process from sealing snapshots and from trusting
// any seal: for an instance whose config folder is not its user's own.
func DisableSeal() { sealOff.Store(true) }

// sealKey returns the secret, nil if sealing is off or the config folder
// cannot be used.
func sealKey() []byte {
	if sealOff.Load() {
		return nil
	}
	s := secret()
	if s == "" {
		return nil
	}
	key, err := hex.DecodeString(s)
	if err != nil {
		return nil
	}
	return key
}

// DeriveKey returns a key for purpose (a fixed label) derived from the
// secret snapshots are sealed with, so that only processes of this user
// that can read the config folder know it; ok is false if there is no
// secret (see sealKey).
func DeriveKey(purpose string) (key [32]byte, ok bool) {
	secret := sealKey()
	if secret == nil {
		return key, false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("Moraina key\x00" + purpose))
	copy(key[:], mac.Sum(nil))
	return key, true
}

// sealOf computes the seal of a snapshot of format version minorVersion
// with meta (its Seal ignored) and records whose compressed bytes have the
// SHA-256 body.
func sealOf(key []byte, minorVersion int, meta Meta, body []byte) string {
	meta.Seal, meta.Sealed = "", false
	// The metadata as this version reads it, not as the file spells it:
	// its fields are what the seal vouches for.
	canon, err := json.Marshal(meta)
	if err != nil {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(sealContext))
	var n [12]byte
	binary.LittleEndian.PutUint16(n[0:], major)
	binary.LittleEndian.PutUint16(n[2:], uint16(minorVersion))
	binary.LittleEndian.PutUint64(n[4:], uint64(len(canon)))
	mac.Write(n[:])
	mac.Write(canon)
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// sealPlaceholder stands in for the seal in the header until the records
// are written; it has the seal's length, so the header keeps its size.
var sealPlaceholder = strings.Repeat("0", sealLen)

// checkSeal reports whether meta's seal is valid for records whose
// compressed bytes have the SHA-256 body.
func checkSeal(minorVersion int, meta *Meta, body []byte) bool {
	if len(meta.Seal) != sealLen {
		return false
	}
	key := sealKey()
	if key == nil {
		return false
	}
	want := sealOf(key, minorVersion, *meta, body)
	return want != "" && hmac.Equal([]byte(want), []byte(strings.ToLower(meta.Seal)))
}

// hashingReader passes the compressed records to the gzip reader and
// hashes them on the way. It is an io.ByteReader, so that gzip reads no
// further than the end of its member (a check of the reader's), and hashes
// single bytes in batches.
type hashingReader struct {
	r   *bufio.Reader
	h   hash.Hash
	buf []byte
}

func newHashingReader(r *bufio.Reader) *hashingReader {
	return &hashingReader{r: r, h: sha256.New(), buf: make([]byte, 0, 4096)}
}

func (x *hashingReader) flush() {
	x.h.Write(x.buf)
	x.buf = x.buf[:0]
}

func (x *hashingReader) Read(p []byte) (int, error) {
	n, err := x.r.Read(p)
	x.flush()
	x.h.Write(p[:n])
	return n, err
}

func (x *hashingReader) ReadByte() (byte, error) {
	b, err := x.r.ReadByte()
	if err == nil {
		x.buf = append(x.buf, b)
		if len(x.buf) == cap(x.buf) {
			x.flush()
		}
	}
	return b, err
}

// sum returns the hash of everything read.
func (x *hashingReader) sum() []byte {
	x.flush()
	return x.h.Sum(nil)
}
