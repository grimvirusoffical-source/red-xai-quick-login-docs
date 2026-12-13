// Package devicekey is the registered-Mac (device) key that signs upload challenges (SPEC §7.5, R18).
//
// A developer registers a device once (its public key, from a signed-in session with a fresh 2FA step).
// Every upload then starts with a one-time challenge from ra-core that the device key signs, so an API key
// alone, copied to another machine, cannot upload.
//
// Two kinds of key:
//   - KindSoftware ("software-ed25519"): an Ed25519 key kept in the keystore (file store on Linux, Keychain
//     on macOS). Works everywhere; this is what Linux and CI use.
//   - KindSecureEnclave ("secure-enclave-p256"): a P-256 key that never leaves the Mac's Secure Enclave. The
//     server verifies these signatures (ECDSA P-256, ASN.1), and that is tested with a software P-256 key.
//     The macOS signer is NOT implemented: NewSecureEnclave compiles on darwin but returns
//     ErrSecureEnclaveNotBuilt (it needs CryptoKit/Security via cgo or the Swift launcher shell, and a Mac).
package devicekey

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Key kinds.
const (
	KindSoftware      = "software-ed25519"
	KindSecureEnclave = "secure-enclave-p256"
)

// ErrSecureEnclaveNotBuilt is returned by the macOS Secure Enclave signer, which is a labelled stub.
var ErrSecureEnclaveNotBuilt = errors.New("the Secure Enclave device key is not built yet (stub); use a software device key (ql device init)")

// Signer signs upload challenges.
type Signer interface {
	Kind() string
	PublicKey() []byte // Ed25519: 32 raw bytes; P-256: PKIX DER
	Sign(msg []byte) ([]byte, error)
}

// Software is an Ed25519 device key.
type Software struct{ Priv ed25519.PrivateKey }

func (s Software) Kind() string      { return KindSoftware }
func (s Software) PublicKey() []byte { return []byte(s.Priv.Public().(ed25519.PublicKey)) }
func (s Software) Sign(msg []byte) ([]byte, error) {
	return ed25519.Sign(s.Priv, msg), nil
}

// NewSoftware makes a fresh Ed25519 device key.
func NewSoftware() (Software, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	return Software{Priv: priv}, err
}

// P256 is a P-256 key in memory. It stands in for the Secure Enclave in tests: same algorithm and wire
// format, but the private key is NOT protected by hardware. Never offered by ql.
type P256 struct{ Priv *ecdsa.PrivateKey }

func (p P256) Kind() string { return KindSecureEnclave }
func (p P256) PublicKey() []byte {
	der, _ := x509.MarshalPKIXPublicKey(&p.Priv.PublicKey)
	return der
}
func (p P256) Sign(msg []byte) ([]byte, error) {
	h := sha256.Sum256(msg)
	return ecdsa.SignASN1(rand.Reader, p.Priv, h[:])
}

// NewP256ForTests makes an in-memory P-256 key (tests only).
func NewP256ForTests() (P256, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return P256{Priv: k}, err
}

// Fingerprint is the short public id of a device key: "dk_" + 16 hex of sha256(kind|pub).
func Fingerprint(kind string, pub []byte) string {
	h := sha256.Sum256(append([]byte(kind+"|"), pub...))
	return "dk_" + hex.EncodeToString(h[:8])
}

// ParsePublic checks a public key of a kind.
func ParsePublic(kind string, pub []byte) error {
	switch kind {
	case KindSoftware:
		if len(pub) != ed25519.PublicKeySize {
			return errors.New("an Ed25519 device key is 32 bytes")
		}
		return nil
	case KindSecureEnclave:
		k, err := x509.ParsePKIXPublicKey(pub)
		if err != nil {
			return errors.New("a Secure Enclave device key is a PKIX DER P-256 public key")
		}
		ec, ok := k.(*ecdsa.PublicKey)
		if !ok || ec.Curve != elliptic.P256() {
			return errors.New("a Secure Enclave device key must be P-256")
		}
		return nil
	}
	return fmt.Errorf("unknown device key kind %q", kind)
}

// Verify checks a signature by a device key.
func Verify(kind string, pub, msg, sig []byte) bool {
	if ParsePublic(kind, pub) != nil {
		return false
	}
	switch kind {
	case KindSoftware:
		return ed25519.Verify(ed25519.PublicKey(pub), msg, sig)
	case KindSecureEnclave:
		k, _ := x509.ParsePKIXPublicKey(pub)
		h := sha256.Sum256(msg)
		return ecdsa.VerifyASN1(k.(*ecdsa.PublicKey), h[:], sig)
	}
	return false
}

// UploadMessage is what a device signs to start an upload: domain-separated, and bound to the challenge,
// the team, the device and the exact file (size and sha256).
func UploadMessage(nonce string, team int64, fingerprint string, size int64, sha256hex string) []byte {
	return []byte(strings.Join([]string{"rottenapple-upload-device-v1", nonce, strconv.FormatInt(team, 10), fingerprint,
		strconv.FormatInt(size, 10), strings.ToLower(sha256hex)}, "\n"))
}

// HubMessage is what a device signs for a dev-hub request (pairing, certificate request, key check):
// domain-separated by purpose, then the request's fields one per line.
func HubMessage(purpose string, fields ...string) []byte {
	return []byte(strings.Join(append([]string{"rottenapple-devhub-v1", purpose}, fields...), "\n"))
}

// EncodeSoftware / DecodeSoftware store a software key as hex of the 64-byte private key.
func EncodeSoftware(s Software) []byte { return []byte(hex.EncodeToString(s.Priv)) }

func DecodeSoftware(b []byte) (Software, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return Software{}, errors.New("not a device key")
	}
	return Software{Priv: ed25519.PrivateKey(raw)}, nil
}
