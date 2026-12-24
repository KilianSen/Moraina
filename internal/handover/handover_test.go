package handover

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"
)

var testKey = [32]byte{1, 2, 3}

func testRequest(now time.Time) Request {
	return Request{Args: []string{`C:\Moraina\Moraina.exe`, "--scan", `D:\data`}, WorkingDir: `C:\Users\u`, Time: now.UnixMilli()}
}

func TestRoundTrip(t *testing.T) {
	now := time.Now()
	frame, err := Encode(testKey, "chan", testRequest(now))
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(append(frame, "trailing"...))
	got, err := Decode(r, testKey, "chan", now)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Args, "|") != strings.Join(testRequest(now).Args, "|") || got.WorkingDir != `C:\Users\u` {
		t.Errorf("got %+v", got)
	}
	if r.Len() != len("trailing") {
		t.Errorf("read past the frame: %d left", r.Len())
	}
}

func TestAuthFailures(t *testing.T) {
	now := time.Now()
	frame, err := Encode(testKey, "chan", testRequest(now))
	if err != nil {
		t.Fatal(err)
	}
	other := testKey
	other[0] ^= 1
	if _, err := Decode(bytes.NewReader(frame), other, "chan", now); !errors.Is(err, ErrAuth) {
		t.Errorf("other key: %v", err)
	}
	if _, err := Decode(bytes.NewReader(frame), testKey, "other channel", now); !errors.Is(err, ErrAuth) {
		t.Errorf("other channel: %v", err)
	}
	for _, i := range []int{headerLen, headerLen + nonceLen, len(frame) - 1} {
		bad := bytes.Clone(frame)
		bad[i] ^= 0x40
		if _, err := Decode(bytes.NewReader(bad), testKey, "chan", now); !errors.Is(err, ErrAuth) {
			t.Errorf("byte %d flipped: %v", i, err)
		}
	}
	if _, err := Decode(bytes.NewReader(frame), testKey, "chan", now.Add(MaxAge+time.Second)); !errors.Is(err, ErrStale) {
		t.Errorf("old request: %v", err)
	}
	if _, err := Decode(bytes.NewReader(frame), testKey, "chan", now.Add(-MaxAge-time.Second)); !errors.Is(err, ErrStale) {
		t.Errorf("request from the future: %v", err)
	}
}

func TestFraming(t *testing.T) {
	now := time.Now()
	frame, err := Encode(testKey, "chan", testRequest(now))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		"empty":       nil,
		"short head":  frame[:5],
		"bad magic":   append([]byte("XVH1"), frame[4:]...),
		"truncated":   frame[:len(frame)-3],
		"tiny length": binary.BigEndian.AppendUint32([]byte(magic), nonceLen+tagLen-1),
	}
	for name, data := range cases {
		if _, err := Decode(bytes.NewReader(data), testKey, "chan", now); !errors.Is(err, ErrFrame) {
			t.Errorf("%s: %v, want ErrFrame", name, err)
		}
	}
}

// A header announcing more than MaxFrame is refused before anything more
// is read.
func TestSizeCaps(t *testing.T) {
	now := time.Now()
	huge := binary.BigEndian.AppendUint32([]byte(magic), MaxFrame+1)
	r := &countingReader{r: bytes.NewReader(append(huge, make([]byte, 1024)...))}
	if _, err := Decode(r, testKey, "chan", now); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge header: %v", err)
	}
	if r.n != headerLen {
		t.Errorf("read %d bytes, want only the header", r.n)
	}
	big := testRequest(now)
	big.Args = append(big.Args, strings.Repeat("x", MaxFrame))
	if _, err := Encode(testKey, "chan", big); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge argument: %v", err)
	}
	many := testRequest(now)
	many.Args = make([]string, MaxArgs+1)
	if _, err := Encode(testKey, "chan", many); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too many arguments: %v", err)
	}
}

type countingReader struct {
	r *bytes.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}
