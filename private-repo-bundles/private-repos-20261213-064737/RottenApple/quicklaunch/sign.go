package quicklaunch

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// Detached Ed25519 signatures over a manifest file (`ql sign`).
//
// This is NOT the .rarxai package signature. `ql pack` signs the whole package (manifest plus
// payload Merkle root) and chains the developer key to a trust root; the signature here covers one
// manifest file by itself, under a different domain string so the two can never be confused or
// replayed into each other. A manifest signature proves "whoever holds this key signed these exact
// bytes"; it says nothing about who that is unless the verifier already trusts the public key.
//
// The private key lives in a local key file (hex, as written by ra-ca) or the keystore, and is
// never printed, logged or put in an error message.

const (
	sigDomain  = "RottenApple/ql-manifest-sig/v1\x00"
	sigVersion = 1
	// MaxManifestFile is the largest manifest `ql sign` accepts.
	MaxManifestFile = 1 << 20
)

// ManifestSig is the detached signature file (JSON).
type ManifestSig struct {
	V      int    `json:"v"`
	Alg    string `json:"alg"`
	KeyID  string `json:"keyId"`  // first 16 hex chars of SHA-256(public key)
	Pub    string `json:"pub"`    // public key, hex
	SHA256 string `json:"sha256"` // SHA-256 of the manifest bytes, hex
	Sig    string `json:"sig"`    // signature, hex
}

func sigMsg(sum [32]byte) []byte { return append([]byte(sigDomain), sum[:]...) }

// KeyID is the short public identifier of a public key.
func KeyID(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return hex.EncodeToString(h[:8])
}

// ParseSigningKey reads the hex form of an Ed25519 private key (64 bytes, as ra-ca writes it).
// The error never contains the input.
func ParseSigningKey(raw []byte) (ed25519.PrivateKey, error) {
	k, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(k) != ed25519.PrivateKeySize {
		return nil, errors.New("not a valid signing key (expected 64 bytes in hex)")
	}
	// the second half of an Ed25519 private key is its public key: re-derive it from the seed and
	// refuse a key where the two disagree (corruption, or a hand-edited file)
	if !bytes.Equal(ed25519.NewKeyFromSeed(k[:32]), k) {
		return nil, errors.New("signing key is corrupt (public half does not match the seed)")
	}
	return ed25519.PrivateKey(k), nil
}

// CheckKeyFilePerms refuses a key file that other users can read (Unix only; Windows has no
// permission bits to check, which `ql doctor` says out loud).
func CheckKeyFilePerms(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s can be read by other users (mode %o); run: chmod 600 %s", path, fi.Mode().Perm(), path)
	}
	return nil
}

// LoadSigningKeyFile reads a key file after the permission check.
func LoadSigningKeyFile(path string) (ed25519.PrivateKey, error) {
	if err := CheckKeyFilePerms(path); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		for i := range b {
			b[i] = 0
		}
	}()
	k, err := ParseSigningKey(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return k, nil
}

// SignManifest signs the exact bytes of a manifest file. The manifest must be a JSON object.
func SignManifest(manifest []byte, key ed25519.PrivateKey) (*ManifestSig, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("bad signing key")
	}
	if err := checkManifestBytes(manifest); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(manifest)
	pub := key.Public().(ed25519.PublicKey)
	return &ManifestSig{V: sigVersion, Alg: "ed25519", KeyID: KeyID(pub), Pub: hex.EncodeToString(pub),
		SHA256: hex.EncodeToString(sum[:]), Sig: hex.EncodeToString(ed25519.Sign(key, sigMsg(sum)))}, nil
}

func checkManifestBytes(b []byte) error {
	if len(b) == 0 || len(b) > MaxManifestFile {
		return fmt.Errorf("a manifest must be 1 to %d bytes", MaxManifestFile)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return errors.New("the manifest is not a JSON object")
	}
	return nil
}

// Encode returns the signature file's bytes.
func (s *ManifestSig) Encode() []byte {
	b, _ := json.MarshalIndent(s, "", "  ")
	return append(b, '\n')
}

// ParseManifestSig reads a signature file.
func ParseManifestSig(b []byte) (*ManifestSig, error) {
	if len(b) > 4096 {
		return nil, errors.New("signature file too large")
	}
	var s ManifestSig
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, errors.New("signature file is not valid JSON")
	}
	if s.V != sigVersion || s.Alg != "ed25519" {
		return nil, fmt.Errorf("unsupported signature version %d / algorithm %q", s.V, s.Alg)
	}
	return &s, nil
}

// VerifiedSig is the outcome of a successful verification.
type VerifiedSig struct {
	Pub   ed25519.PublicKey
	KeyID string
	// Trusted is true only when the caller supplied the public key to trust and it matched. With
	// no trusted key the signature is merely self-consistent: anyone can produce such a signature.
	Trusted bool
}

// ErrBadSignature is returned for every kind of verification failure.
var ErrBadSignature = errors.New("the signature does not match this manifest")

// VerifyManifestSig checks sig against the manifest. If trusted is non-nil the signature must be
// from exactly that key.
func VerifyManifestSig(manifest []byte, sig *ManifestSig, trusted ed25519.PublicKey) (*VerifiedSig, error) {
	if err := checkManifestBytes(manifest); err != nil {
		return nil, err
	}
	pub, err := hex.DecodeString(sig.Pub)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, ErrBadSignature
	}
	raw, err := hex.DecodeString(sig.Sig)
	if err != nil || len(raw) != ed25519.SignatureSize {
		return nil, ErrBadSignature
	}
	sum := sha256.Sum256(manifest)
	if hex.EncodeToString(sum[:]) != sig.SHA256 {
		return nil, ErrBadSignature
	}
	if trusted != nil && !trusted.Equal(ed25519.PublicKey(pub)) {
		return nil, errors.New("the signature is from a different key than the one you trust")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), sigMsg(sum), raw) {
		return nil, ErrBadSignature
	}
	return &VerifiedSig{Pub: pub, KeyID: KeyID(pub), Trusted: trusted != nil}, nil
}
