// Package handover passes a launch's command line to a Moraina running as
// administrator for the same user. The single instance hand-over Wails
// does (a window message on Windows) cannot reach an elevated process from
// a normal one: Windows' message filter (UIPI) drops it, so a "Scan with
// Moraina" while an elevated Moraina runs used to start a second instance
// with a second tray icon. The elevated instance listens on a named pipe
// only the launching user may write to (pipe_windows.go); this file is
// the message that goes through it.
//
// A request is one frame:
//
//	magic   4 bytes "DVH1"
//	length  uint32, big endian: the bytes that follow, at most MaxFrame
//	nonce   12 bytes
//	sealed  AES-256-GCM of the JSON Request, with the magic and the
//	        channel's name as associated data
//
// The key is derived from the user's secret in the config folder (see
// snapshot.DeriveKey), which only this user's processes can read: the
// pipe's access list is the boundary, the key makes sure the request
// comes from a Moraina of the same user and configuration, and the
// associated data that it was meant for this channel (a request sealed
// for Wails' hand-over, or for another session, does not open here). The
// answer is one byte, Accepted or Refused.
package handover

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	magic = "DVH1"
	// MaxFrame caps what follows a frame's header: a Windows command
	// line has at most 32767 UTF-16 characters, which JSON spells in at
	// most six bytes each.
	MaxFrame = 256 << 10
	// MaxArgs caps how many arguments a request may carry.
	MaxArgs = 256
	// MaxAge is how far a request's time may be from the receiver's
	// clock.
	MaxAge = 2 * time.Minute

	nonceLen  = 12
	tagLen    = 16
	headerLen = len(magic) + 4
)

// The answer to a request.
const (
	Accepted byte = 'Y'
	Refused  byte = 'N'
)

// Request is a launch handed over: its command line (with the program
// first) and working directory, and when it was made.
type Request struct {
	Args       []string `json:"args"`
	WorkingDir string   `json:"workingDir"`
	// Time is when the request was made, unix milliseconds.
	Time int64 `json:"time"`
}

var (
	// ErrFrame is returned for data that is not a request frame.
	ErrFrame = errors.New("not a hand-over request")
	// ErrTooLarge is returned for a request over MaxFrame or MaxArgs.
	ErrTooLarge = errors.New("hand-over request too large")
	// ErrAuth is returned for a request that does not open with the key
	// and channel: sealed by someone without the user's secret, for
	// another channel, or changed.
	ErrAuth = errors.New("hand-over request not authentic")
	// ErrStale is returned for a request whose time is more than MaxAge
	// from now.
	ErrStale = errors.New("hand-over request too old")
)

// Encode seals req for channel with key into a frame.
func Encode(key [32]byte, channel string, req Request) ([]byte, error) {
	if len(req.Args) > MaxArgs {
		return nil, ErrTooLarge
	}
	plain, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	n := nonceLen + len(plain) + tagLen
	if n > MaxFrame {
		return nil, ErrTooLarge
	}
	out := make([]byte, headerLen+nonceLen, headerLen+n)
	copy(out, magic)
	binary.BigEndian.PutUint32(out[len(magic):], uint32(n))
	nonce := out[headerLen:]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(out, nonce, plain, associated(channel)), nil
}

// Decode reads one frame from r and opens it with key for channel. It
// reads no more than the header says, and refuses a header announcing
// more than MaxFrame before reading the rest.
func Decode(r io.Reader, key [32]byte, channel string, now time.Time) (Request, error) {
	var head [headerLen]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return Request{}, fmt.Errorf("%w: %w", ErrFrame, err)
	}
	if string(head[:len(magic)]) != magic {
		return Request{}, ErrFrame
	}
	n := binary.BigEndian.Uint32(head[len(magic):])
	switch {
	case n > MaxFrame:
		return Request{}, ErrTooLarge
	case n < nonceLen+tagLen:
		return Request{}, ErrFrame
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return Request{}, fmt.Errorf("%w: %w", ErrFrame, err)
	}
	aead, err := newAEAD(key)
	if err != nil {
		return Request{}, err
	}
	plain, err := aead.Open(nil, body[:nonceLen], body[nonceLen:], associated(channel))
	if err != nil {
		return Request{}, ErrAuth
	}
	var req Request
	if err := json.Unmarshal(plain, &req); err != nil {
		return Request{}, fmt.Errorf("%w: %w", ErrFrame, err)
	}
	if len(req.Args) > MaxArgs {
		return Request{}, ErrTooLarge
	}
	if d := now.Sub(time.UnixMilli(req.Time)); d > MaxAge || d < -MaxAge {
		return Request{}, ErrStale
	}
	return req, nil
}

// associated is the associated data of a frame for channel.
func associated(channel string) []byte {
	return []byte(magic + "\x00" + channel)
}

func newAEAD(key [32]byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
