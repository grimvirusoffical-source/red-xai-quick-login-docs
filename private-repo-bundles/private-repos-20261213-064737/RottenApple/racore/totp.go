package racore

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"hash"
	"net/url"
	"strings"
	"time"
)

// TOTP (RFC 6238) on HOTP (RFC 4226), standard library only. Authenticator apps use SHA-1, 6
// digits and a 30 s step; the other algorithms exist so the RFC test vectors can be checked.

// TOTPAlgo selects the HMAC hash.
type TOTPAlgo int

const (
	SHA1 TOTPAlgo = iota
	SHA256
	SHA512
)

func (a TOTPAlgo) newHash() func() hash.Hash {
	switch a {
	case SHA256:
		return sha256.New
	case SHA512:
		return sha512.New
	}
	return sha1.New
}

// HOTP computes the RFC 4226 value for counter.
func HOTP(secret []byte, counter uint64, digits int, algo TOTPAlgo) string {
	mac := hmac.New(algo.newHash(), secret)
	var c [8]byte
	binary.BigEndian.PutUint64(c[:], counter)
	mac.Write(c[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[off]&0x7f) << 24) | (uint32(sum[off+1]) << 16) | (uint32(sum[off+2]) << 8) | uint32(sum[off+3])
	mod := uint32(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, code%mod)
}

// TOTPStep is the time step number for t.
func TOTPStep(t time.Time, period int) int64 { return t.Unix() / int64(period) }

// TOTP computes the code for time t.
func TOTP(secret []byte, t time.Time, period, digits int, algo TOTPAlgo) string {
	return HOTP(secret, uint64(TOTPStep(t, period)), digits, algo)
}

// TOTPParams are what ra-core uses for authenticator apps.
const (
	TOTPPeriod = 30
	TOTPDigits = 6
	// TOTPWindow is how many steps either side of now are accepted (clock drift): +-1 step.
	TOTPWindow = 1
)

// VerifyTOTP checks code against the steps around now. lastUsed is the highest step already
// accepted for this secret; a code from a step <= lastUsed is rejected (replay protection,
// RFC 6238 §5.2). It returns the accepted step.
func VerifyTOTP(secret []byte, code string, now time.Time, lastUsed int64) (step int64, ok bool) {
	if len(code) != TOTPDigits {
		return 0, false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	cur := TOTPStep(now, TOTPPeriod)
	ok = false
	// Check every candidate in constant time per comparison; pick the newest matching step.
	for d := -TOTPWindow; d <= TOTPWindow; d++ {
		s := cur + int64(d)
		if s < 0 {
			continue
		}
		want := HOTP(secret, uint64(s), TOTPDigits, SHA1)
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 && s > lastUsed {
			if !ok || s > step {
				step, ok = s, true
			}
		}
	}
	return step, ok
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a fresh 160-bit secret and its base32 form.
func NewTOTPSecret() ([]byte, string, error) {
	s := make([]byte, 20)
	if _, err := rand.Read(s); err != nil {
		return nil, "", err
	}
	return s, b32.EncodeToString(s), nil
}

// DecodeTOTPSecret parses a base32 secret (case and spaces tolerated).
func DecodeTOTPSecret(s string) ([]byte, error) {
	s = strings.ToUpper(strings.ReplaceAll(s, " ", ""))
	return b32.DecodeString(s)
}

// OTPAuthURI is the otpauth:// URI that authenticator apps import (usually as a QR code).
func OTPAuthURI(issuer, account, b32secret string) string {
	v := url.Values{}
	v.Set("secret", b32secret)
	v.Set("issuer", issuer)
	v.Set("algorithm", "SHA1")
	v.Set("digits", fmt.Sprint(TOTPDigits))
	v.Set("period", fmt.Sprint(TOTPPeriod))
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) + "?" + v.Encode()
}
