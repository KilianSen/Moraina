// Command updatekey manages the key that signs Moraina releases for the
// updater (see internal/update/pubkey.go).
//
//	go run ./tools/updatekey generate
//	    prints a new key pair: the private key goes into the secret
//	    UPDATE_SIGNING_KEY of the repository's "release" environment, the
//	    public key into internal/update/pubkey.go. Keep the private key
//	    nowhere else.
//
//	UPDATE_SIGNING_KEY=... go run ./tools/updatekey sign SHA256SUMS > SHA256SUMS.sig
//	    signs a checksums file (the release workflow does this).
//
//	go run ./tools/updatekey verify SHA256SUMS SHA256SUMS.sig [public key]
//	    checks a signature with the built-in or the given public key.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"moraina/internal/update"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "updatekey:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: updatekey generate | sign <file> | verify <file> <sig> [public key]")
	}
	switch args[0] {
	case "generate":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		fmt.Println("Private key (secret UPDATE_SIGNING_KEY of the \"release\" environment, keep it secret):")
		fmt.Println("  " + base64.StdEncoding.EncodeToString(priv.Seed()))
		fmt.Println("Public key (PublicKey in internal/update/pubkey.go):")
		fmt.Println("  " + base64.StdEncoding.EncodeToString(pub))
		return nil
	case "sign":
		if len(args) != 2 {
			return errors.New("usage: updatekey sign <file>")
		}
		key, err := privateKey(os.Getenv("UPDATE_SIGNING_KEY"))
		if err != nil {
			return err
		}
		if err := matchesBuiltin(key); err != nil {
			return err
		}
		data, err := os.ReadFile(args[1]) //nolint:gosec // G703: a file the caller names on the command line
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(update.Sign(data, key))
		return err
	case "verify":
		if len(args) != 3 && len(args) != 4 {
			return errors.New("usage: updatekey verify <file> <sig> [public key]")
		}
		pubText := update.PublicKey
		if len(args) == 4 {
			pubText = args[3]
		}
		pub, err := base64.StdEncoding.DecodeString(pubText)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			return errors.New("no valid public key (internal/update/pubkey.go still has the placeholder?)")
		}
		data, err := os.ReadFile(args[1]) //nolint:gosec // G703: a file the caller names on the command line
		if err != nil {
			return err
		}
		sig, err := os.ReadFile(args[2]) //nolint:gosec // G703: a file the caller names on the command line
		if err != nil {
			return err
		}
		if _, err := update.VerifySums(data, sig, pub); err != nil {
			return err
		}
		fmt.Println("signature OK")
		return nil
	}
	return fmt.Errorf("unknown command %q", args[0])
}

// matchesBuiltin refuses a key whose public key is not the one built into
// Moraina (internal/update/pubkey.go): released builds would refuse its
// signatures, so a release signed with it could never be installed by the
// updater.
func matchesBuiltin(key ed25519.PrivateKey) error {
	pub, _ := key.Public().(ed25519.PublicKey)
	if got := base64.StdEncoding.EncodeToString(pub); got != update.PublicKey {
		return fmt.Errorf("UPDATE_SIGNING_KEY does not match the public key in internal/update/pubkey.go "+
			"(its public key is %s): Moraina would refuse the signature", got)
	}
	return nil
}

// privateKey decodes the base64 seed of an ed25519 key.
func privateKey(s string) (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("UPDATE_SIGNING_KEY is not a base64 ed25519 seed (see `updatekey generate`)")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
