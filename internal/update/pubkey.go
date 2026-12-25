package update

import (
	"crypto/ed25519"
	"encoding/base64"
)

// PublicKey is the ed25519 public key (base64) that signs the SHA256SUMS
// file of every release (SHA256SUMS.sig). It is committed here rather than
// injected at build time, so that someone who gets hold of the CI secrets
// alone cannot make Moraina trust another key.
//
// To set it up, run `go run ./tools/updatekey generate`, store the private
// key it prints as the secret UPDATE_SIGNING_KEY of the "release"
// environment and paste the public key here. Set to placeholderKey (a fork
// without its own key), Moraina only tells the user about new releases
// (with a link to the download page) instead of installing them.
const PublicKey = "UIFQ035xIhz7nMhhhGT8U5EWBKXy3J9MDK7EfHh0Q8I="

// placeholderKey marks that no key was set up yet.
const placeholderKey = "PLACEHOLDER-run-go-run-./tools/updatekey-generate"

// publicKey returns the key releases are verified with, false while
// PublicKey is the placeholder (or not a valid key).
func publicKey() (ed25519.PublicKey, bool) {
	return parsePublicKey(PublicKey)
}

// parsePublicKey decodes a base64 ed25519 public key.
func parsePublicKey(s string) (ed25519.PublicKey, bool) {
	if s == placeholderKey {
		return nil, false
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, false
	}
	return ed25519.PublicKey(b), true
}

// KeyConfigured reports whether a real public key is built in, so that
// updates can be installed.
func KeyConfigured() bool {
	_, ok := publicKey()
	return ok
}

// BuiltinKey returns the built-in public key, nil while it is the
// placeholder.
func BuiltinKey() ed25519.PublicKey {
	k, _ := publicKey()
	return k
}
