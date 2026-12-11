// Command updatesign is the offline release-manager tool for the UI M68 signed
// update manifest. It signs the exact manifest bytes with an Ed25519 key or
// verifies a detached signature with the pinned public key.
//
// The private key never enters the repository: point -key at a file outside the
// checkout that contains the base64 raw 32-byte seed or 64-byte private key.
// The public key file contains the base64 raw 32-byte public key.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"strings"
)

func readKey(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("base64 key: %w", err)
	}
	return key, nil
}

func main() {
	mode := flag.String("mode", "sign", "sign|verify")
	keyPath := flag.String("key", "", "base64 private key file (sign)")
	pubPath := flag.String("pub", "", "base64 public key file (verify)")
	inPath := flag.String("in", "", "manifest file")
	sigPath := flag.String("sig", "", "detached signature file (verify) or output for sign")
	outPath := flag.String("out", "", "signature output file (sign)")
	flag.Parse()

	if strings.TrimSpace(*inPath) == "" {
		fail("-in is required")
	}
	manifest, err := os.ReadFile(*inPath)
	if err != nil {
		fail("read manifest: %v", err)
	}

	switch *mode {
	case "sign":
		if *keyPath == "" {
			fail("-key is required for sign")
		}
		raw, err := readKey(*keyPath)
		if err != nil {
			fail("read key: %v", err)
		}
		var priv ed25519.PrivateKey
		switch len(raw) {
		case ed25519.SeedSize:
			priv = ed25519.NewKeyFromSeed(raw)
		case ed25519.PrivateKeySize:
			priv = ed25519.PrivateKey(raw)
		default:
			fail("key must be a 32-byte seed or 64-byte private key, got %d bytes", len(raw))
		}
		sig := ed25519.Sign(priv, manifest)
		encoded := base64.StdEncoding.EncodeToString(sig) + "\n"
		out := *outPath
		if out == "" {
			out = *inPath + ".sig"
		}
		if err := os.WriteFile(out, []byte(encoded), 0o644); err != nil {
			fail("write signature: %v", err)
		}
		fmt.Printf("signed %s -> %s\n", *inPath, out)
	case "verify":
		if *pubPath == "" || *sigPath == "" {
			fail("-pub and -sig are required for verify")
		}
		raw, err := readKey(*pubPath)
		if err != nil {
			fail("read public key: %v", err)
		}
		if len(raw) != ed25519.PublicKeySize {
			fail("public key must be 32 bytes, got %d", len(raw))
		}
		sigRaw, err := os.ReadFile(*sigPath)
		if err != nil {
			fail("read signature: %v", err)
		}
		sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigRaw)))
		if err != nil {
			fail("base64 signature: %v", err)
		}
		if !ed25519.Verify(ed25519.PublicKey(raw), manifest, sig) {
			fail("signature does not verify")
		}
		fmt.Printf("verified %s with %s\n", *inPath, *sigPath)
	default:
		fail("unknown mode %q (sign|verify)", *mode)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "updatesign: "+format+"\n", args...)
	os.Exit(2)
}
