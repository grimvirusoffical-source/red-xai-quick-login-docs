// Package crypto has the password hash (argon2id), token helpers, the data key (AES-256-GCM sealing and
// IP hashing) and TOTP (RFC 6238). The argon2id format and TOTP code follow Rotten Apple's racore.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

// ArgonParams are argon2id parameters.
type ArgonParams struct {
	MemoryKiB uint32
	Time      uint32
	Threads   uint8
}

var (
	// DefaultArgon is production (same as RedX and Rotten Apple: m=19456 KiB, t=2, p=1, OWASP minimum).
	DefaultArgon = ArgonParams{MemoryKiB: 19456, Time: 2, Threads: 1}
	// TestArgon keeps the test suite fast.
	TestArgon = ArgonParams{MemoryKiB: 64, Time: 1, Threads: 1}
)

// HashPassword returns "argon2id$v=19$m=..,t=..,p=..$<salt>$<hash>".
func HashPassword(pw string, p ArgonParams) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	h := argon2.IDKey([]byte(pw), salt, p.Time, p.MemoryKiB, p.Threads, 32)
	return fmt.Sprintf("argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.MemoryKiB, p.Time, p.Threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(h)), nil
}

// VerifyPassword checks pw against an encoded hash in constant time; malformed hashes fail.
func VerifyPassword(pw, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" || parts[1] != "v=19" {
		return false
	}
	var p ArgonParams
	for _, kv := range strings.Split(parts[2], ",") {
		k, v, ok := strings.Cut(kv, "=")
		n, err := strconv.ParseUint(v, 10, 32)
		if !ok || err != nil {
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
	if p.MemoryKiB == 0 || p.MemoryKiB > 1<<20 || p.Time == 0 || p.Time > 20 || p.Threads == 0 {
		return false
	}
	salt, e1 := base64.RawStdEncoding.DecodeString(parts[3])
	want, e2 := base64.RawStdEncoding.DecodeString(parts[4])
	if e1 != nil || e2 != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, p.Time, p.MemoryKiB, p.Threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// DummyHash is verified against when the login is unknown, so timing does not reveal which accounts exist.
var dummyHashes = map[ArgonParams]string{}

// Dummy returns a valid hash for p (cached).
func Dummy(p ArgonParams) string {
	if h, ok := dummyHashes[p]; ok {
		return h
	}
	h, _ := HashPassword("Dummy-Password-For-Timing-1", p)
	dummyHashes[p] = h
	return h
}

// Token returns prefix + 32 random bytes (base64url).
func Token(prefix string) string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// ID returns prefix + 26 random base32 characters (130 bits).
func ID(prefix string) string {
	b := make([]byte, 17)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + b32.EncodeToString(b)[:26]
}

// HashToken is the storage key of a token: SHA-256 hex.
func HashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// DataKey seals small secrets (TOTP secrets, phone numbers) and hashes IPs.
type DataKey struct{ k []byte }

// NewDataKey needs exactly 32 bytes.
func NewDataKey(k []byte) (*DataKey, error) {
	if len(k) != 32 {
		return nil, errors.New("data key must be 32 bytes")
	}
	return &DataKey{k: append([]byte(nil), k...)}, nil
}

// ParseDataKey decodes a base64 (std or url) 32-byte key.
func ParseDataKey(s string) (*DataKey, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == 32 {
			return NewDataKey(b)
		}
	}
	return nil, errors.New("data key must be 32 bytes in base64")
}

// RandomDataKey returns a fresh key and its base64 text.
func RandomDataKey() (*DataKey, string) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	k, _ := NewDataKey(b)
	return k, base64.StdEncoding.EncodeToString(b)
}

func (d *DataKey) aead() cipher.AEAD {
	blk, _ := aes.NewCipher(d.k)
	g, _ := cipher.NewGCM(blk)
	return g
}

// Seal encrypts plain with AES-256-GCM; ad binds it to a context (e.g. the account id).
func (d *DataKey) Seal(plain, ad string) string {
	g := d.aead()
	n := make([]byte, g.NonceSize())
	if _, err := rand.Read(n); err != nil {
		panic(err)
	}
	return base64.RawStdEncoding.EncodeToString(g.Seal(n, n, []byte(plain), []byte(ad)))
}

// Open reverses Seal.
func (d *DataKey) Open(sealed, ad string) (string, error) {
	b, err := base64.RawStdEncoding.DecodeString(sealed)
	g := d.aead()
	if err != nil || len(b) < g.NonceSize() {
		return "", errors.New("sealed value is malformed")
	}
	p, err := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], []byte(ad))
	if err != nil {
		return "", errors.New("sealed value does not open")
	}
	return string(p), nil
}

// MAC is HMAC-SHA-256 of s under the data key, hex, cut to n bytes (2n hex chars).
func (d *DataKey) MAC(label, s string, n int) string {
	m := hmac.New(sha256.New, d.k)
	m.Write([]byte(label + "\x00" + s))
	return hex.EncodeToString(m.Sum(nil)[:n])
}

// IPHash is the stored form of an IP address.
func (d *DataKey) IPHash(ip string) string {
	if ip == "" {
		return ""
	}
	return d.MAC("ip", ip, 8)
}

// --- TOTP (RFC 6238, SHA-1, 6 digits, 30 s, +-1 step) ---

const (
	TOTPPeriod = 30
	TOTPDigits = 6
)

// HOTP is RFC 4226.
func HOTP(secret []byte, counter uint64) string {
	mac := hmac.New(sha1.New, secret)
	var c [8]byte
	binary.BigEndian.PutUint64(c[:], counter)
	mac.Write(c[:])
	s := mac.Sum(nil)
	off := s[len(s)-1] & 0x0f
	code := (uint32(s[off]&0x7f) << 24) | (uint32(s[off+1]) << 16) | (uint32(s[off+2]) << 8) | uint32(s[off+3])
	return fmt.Sprintf("%06d", code%1000000)
}

// TOTP is the code for t.
func TOTP(secret []byte, t time.Time) string { return HOTP(secret, uint64(t.Unix()/TOTPPeriod)) }

// VerifyTOTP accepts the code of the current step +-1 newer than lastStep (replay protection) and returns the step.
func VerifyTOTP(secret []byte, code string, now time.Time, lastStep int64) (int64, bool) {
	if len(code) != TOTPDigits {
		return 0, false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	cur := now.Unix() / TOTPPeriod
	var step int64
	ok := false
	for d := int64(-1); d <= 1; d++ {
		s := cur + d
		if s < 0 {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(HOTP(secret, uint64(s))), []byte(code)) == 1 && s > lastStep && (!ok || s > step) {
			step, ok = s, true
		}
	}
	return step, ok
}

// NewTOTPSecret returns a 160-bit secret in base32.
func NewTOTPSecret() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b32.EncodeToString(b)
}

// DecodeTOTPSecret parses base32 (case and spaces tolerated).
func DecodeTOTPSecret(s string) ([]byte, error) {
	return b32.DecodeString(strings.ToUpper(strings.ReplaceAll(s, " ", "")))
}

// OTPAuthURI is what authenticator apps import.
func OTPAuthURI(issuer, account, secret string) string {
	v := url.Values{}
	v.Set("secret", secret)
	v.Set("issuer", issuer)
	v.Set("algorithm", "SHA1")
	v.Set("digits", "6")
	v.Set("period", "30")
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) + "?" + v.Encode()
}

// NumericCode returns an n-digit random code (SMS).
func NumericCode(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	out := make([]byte, n)
	for i := range b {
		out[i] = '0' + b[i]%10
	}
	return string(out)
}
