package racore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// ArgonParams are argon2id parameters. Production uses DefaultArgon (the same as RedX's key
// store: m=19456 KiB, t=2, p=1); tests use TestArgon so the suite stays fast.
type ArgonParams struct {
	MemoryKiB uint32
	Time      uint32
	Threads   uint8
}

var (
	DefaultArgon = ArgonParams{MemoryKiB: 19456, Time: 2, Threads: 1}
	TestArgon    = ArgonParams{MemoryKiB: 64, Time: 1, Threads: 1}
)

const (
	argonSaltLen = 16
	argonKeyLen  = 32
)

// HashSecret returns "argon2id$v=19$m=..,t=..,p=..$<salt b64>$<hash b64>".
func HashSecret(secret string, p ArgonParams) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	h := argon2.IDKey([]byte(secret), salt, p.Time, p.MemoryKiB, p.Threads, argonKeyLen)
	return fmt.Sprintf("argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.MemoryKiB, p.Time, p.Threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(h)), nil
}

// VerifySecret checks secret against an encoded hash in constant time. Malformed hashes fail.
func VerifySecret(secret, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" || parts[1] != "v=19" {
		return false
	}
	var p ArgonParams
	for _, kv := range strings.Split(parts[2], ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return false
		}
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return false
		}
		switch k {
		case "m":
			p.MemoryKiB = uint32(n)
		case "t":
			p.Time = uint32(n)
		case "p":
			p.Threads = uint8(n)
		}
	}
	// refuse absurd parameters from a corrupted record (memory exhaustion)
	if p.MemoryKiB == 0 || p.MemoryKiB > 1<<20 || p.Time == 0 || p.Time > 20 || p.Threads == 0 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[3])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[4])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(secret), salt, p.Time, p.MemoryKiB, p.Threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// RandBase62 returns n random base62 characters (uniform; rejection sampling via big.Int).
func RandBase62(n int) (string, error) {
	out := make([]byte, n)
	max := big.NewInt(int64(len(base62)))
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = base62[v.Int64()]
	}
	return string(out), nil
}

// RandToken returns 32 random bytes as base64url (43 chars).
func RandToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// hid maps a string key to a record id below 2^52 (an exactly-representable Box number). It is
// used to find a record by email, key lookup id, session token hash, IP hash or device id without
// scanning. The record stores the full key, and a different key in the same slot is reported as a
// collision (2^-52 per pair) rather than silently overwritten.
func hid(key string) int64 {
	h := sha256.Sum256([]byte(key))
	return int64(binary.BigEndian.Uint64(h[:8]) >> 12)
}

// sha256hex returns the hex SHA-256 of s.
func sha256hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", h[:])
}

// SecretBox seals small secrets (TOTP seeds) with AES-256-GCM before they are written to RedX.
// The key comes from ra-core's own configuration, never from RedX, so a RedX backup alone does
// not reveal 2FA seeds.
type SecretBox struct{ aead cipher.AEAD }

// NewSecretBox needs a 32-byte key.
func NewSecretBox(key []byte) (*SecretBox, error) {
	if len(key) != 32 {
		return nil, errors.New("secret key must be 32 bytes")
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	a, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return &SecretBox{a}, nil
}

// Seal encrypts plaintext bound to context (for example "totp:<account id>") so a sealed value
// cannot be moved to another record.
func (s *SecretBox) Seal(plaintext, context string) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := s.aead.Seal(nonce, nonce, []byte(plaintext), []byte(context))
	return "v1:" + base64.RawStdEncoding.EncodeToString(ct), nil
}

// Open reverses Seal.
func (s *SecretBox) Open(sealed, context string) (string, error) {
	if !strings.HasPrefix(sealed, "v1:") {
		return "", errors.New("unknown sealed format")
	}
	raw, err := base64.RawStdEncoding.DecodeString(sealed[3:])
	if err != nil || len(raw) < s.aead.NonceSize() {
		return "", errors.New("bad sealed value")
	}
	pt, err := s.aead.Open(nil, raw[:s.aead.NonceSize()], raw[s.aead.NonceSize():], []byte(context))
	if err != nil {
		return "", errors.New("cannot open sealed value")
	}
	return string(pt), nil
}
