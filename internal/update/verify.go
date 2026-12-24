package update

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Release files that carry the checksums and their signature.
const (
	// SumsName lists "sha256  name" for every other file of the release,
	// as sha256sum writes it.
	SumsName = "SHA256SUMS"
	// SigName is the base64 ed25519 signature of SumsName.
	SigName = "SHA256SUMS.sig"
)

// Errors of the verification.
var (
	ErrBadSignature = errors.New("the release's checksums are not signed with Moraina's key")
	ErrNoChecksum   = errors.New("the release's checksums do not list this file")
	ErrBadChecksum  = errors.New("the downloaded file does not match the release's checksum")
)

// maxSumsSize caps SHA256SUMS and its signature.
const maxSumsSize = 64 << 10

// Sign returns the signature of the checksums file, base64 with a newline,
// as SigName holds it. The release workflow signs with it (tools/updatekey).
func Sign(sums []byte, key ed25519.PrivateKey) []byte {
	sig := ed25519.Sign(key, sums)
	return []byte(base64.StdEncoding.EncodeToString(sig) + "\n")
}

// VerifySums checks that sig (SigName's contents) is pub's signature of
// sums (SumsName's), and returns the checksums it lists by file name.
func VerifySums(sums, sig []byte, pub ed25519.PublicKey) (map[string][32]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize || len(pub) != ed25519.PublicKeySize ||
		!ed25519.Verify(pub, sums, raw) {
		return nil, ErrBadSignature
	}
	return ParseSums(sums)
}

// ParseSums reads a file as sha256sum writes it: "<64 hex>  name", or
// "<64 hex> *name" in binary mode, one per line. A name listed twice with
// different checksums is an error.
func ParseSums(data []byte) (map[string][32]byte, error) {
	out := map[string][32]byte{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		hexSum, name, ok := strings.Cut(line, " ")
		name = strings.TrimPrefix(strings.TrimPrefix(name, " "), "*")
		if !ok || name == "" || len(hexSum) != 64 {
			return nil, fmt.Errorf("%s line %d: not \"<sha256>  <name>\"", SumsName, n)
		}
		var sum [32]byte
		if _, err := hex.Decode(sum[:], []byte(hexSum)); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", SumsName, n, err)
		}
		if prev, dup := out[name]; dup && prev != sum {
			return nil, fmt.Errorf("%s lists %s twice", SumsName, name)
		}
		out[name] = sum
	}
	return out, sc.Err()
}

// FileSHA256 returns the SHA-256 of the file at path.
func FileSHA256(path string) ([32]byte, error) {
	var sum [32]byte
	f, err := os.Open(path) //nolint:gosec // a file we downloaded or are about to replace
	if err != nil {
		return sum, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

// VerifyFile checks that the file at path has the checksum want.
func VerifyFile(path string, want [32]byte) error {
	got, err := FileSHA256(path)
	if err != nil {
		return err
	}
	if got != want {
		return ErrBadChecksum
	}
	return nil
}
