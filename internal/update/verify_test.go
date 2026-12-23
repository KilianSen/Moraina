package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func sumLine(data []byte, name string) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:]) + "  " + name + "\n"
}

func TestVerifySums(t *testing.T) {
	pub, priv := newKey(t)
	sums := []byte(sumLine([]byte("a"), "a.exe") + sumLine([]byte("b"), "b.zip"))
	sig := Sign(sums, priv)

	list, err := VerifySums(sums, sig, pub)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list["a.exe"] != sha256.Sum256([]byte("a")) {
		t.Fatalf("list = %v", list)
	}

	tampered := []byte(sumLine([]byte("evil"), "a.exe") + sumLine([]byte("b"), "b.zip"))
	if _, err := VerifySums(tampered, sig, pub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("tampered sums: %v", err)
	}
	other, _ := newKey(t)
	if _, err := VerifySums(sums, sig, other); !errors.Is(err, ErrBadSignature) {
		t.Errorf("other key: %v", err)
	}
	for _, bad := range []string{"", "not base64!", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := VerifySums(sums, []byte(bad), pub); !errors.Is(err, ErrBadSignature) {
			t.Errorf("signature %q: %v", bad, err)
		}
	}
	if _, err := VerifySums(sums, sig, nil); !errors.Is(err, ErrBadSignature) {
		t.Errorf("no key: %v", err)
	}
}

func TestParseSums(t *testing.T) {
	a := sha256.Sum256([]byte("a"))
	h := hex.EncodeToString(a[:])
	list, err := ParseSums([]byte(h + "  plain.exe\r\n" + h + " *binary.zip\n\n"))
	if err != nil || list["plain.exe"] != a || list["binary.zip"] != a {
		t.Fatalf("ParseSums = %v, %v", list, err)
	}
	for _, bad := range []string{"xyz  name\n", h + "\n", h[:63] + "g  name\n", h + "  x\n" + hex.EncodeToString(make([]byte, 32)) + "  x\n"} {
		if _, err := ParseSums([]byte(bad)); err == nil {
			t.Errorf("ParseSums(%q) accepted", bad)
		}
	}
}

func TestVerifyFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyFile(p, sha256.Sum256([]byte("data"))); err != nil {
		t.Error(err)
	}
	if err := VerifyFile(p, sha256.Sum256([]byte("other"))); !errors.Is(err, ErrBadChecksum) {
		t.Errorf("wrong checksum: %v", err)
	}
}

func TestParsePublicKey(t *testing.T) {
	pub, _ := newKey(t)
	if k, ok := parsePublicKey(base64.StdEncoding.EncodeToString(pub)); !ok || !k.Equal(pub) {
		t.Error("valid key refused")
	}
	for _, bad := range []string{placeholderKey, "", "abc", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, ok := parsePublicKey(bad); ok {
			t.Errorf("parsePublicKey(%q) accepted", bad)
		}
	}
	// The committed key is the placeholder until the owner sets one up;
	// this test then reminds whoever changes it that it must parse.
	if PublicKey != placeholderKey && !KeyConfigured() {
		t.Error("PublicKey in pubkey.go is not a valid base64 ed25519 public key")
	}
}
