package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A key that does not match the built-in public key fails, instead of
// signing a release no Moraina would install.
func TestSignRefusesOtherKey(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("UPDATE_SIGNING_KEY", base64.StdEncoding.EncodeToString(priv.Seed()))
	sums := filepath.Join(t.TempDir(), "SHA256SUMS")
	if err := os.WriteFile(sums, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = run([]string{"sign", sums})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("other key: %v", err)
	}
	t.Setenv("UPDATE_SIGNING_KEY", "")
	if err := run([]string{"sign", sums}); err == nil {
		t.Fatal("no key: no error")
	}
}
