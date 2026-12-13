package crypto

import (
	"strings"
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	h, err := HashPassword("Correct-Horse-9", TestArgon)
	if err != nil || !strings.HasPrefix(h, "argon2id$v=19$") {
		t.Fatal(h, err)
	}
	if !VerifyPassword("Correct-Horse-9", h) || VerifyPassword("correct-Horse-9", h) || VerifyPassword("x", "garbage") {
		t.Fatal("verify")
	}
	if VerifyPassword("x", "argon2id$v=19$m=99999999,t=1,p=1$AAAA$AAAA") {
		t.Fatal("absurd params")
	}
}

func TestRFC6238(t *testing.T) {
	secret := []byte("12345678901234567890")
	// RFC 6238 Appendix B, SHA-1, last 6 digits
	for ts, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"} {
		if got := TOTP(secret, time.Unix(ts, 0)); got != want {
			t.Errorf("TOTP(%d) = %s want %s", ts, got, want)
		}
	}
	now := time.Unix(1234567890, 0)
	step, ok := VerifyTOTP(secret, "005924", now, 0)
	if !ok {
		t.Fatal("valid code refused")
	}
	if _, ok := VerifyTOTP(secret, "005924", now, step); ok {
		t.Fatal("replay accepted")
	}
}

func TestSeal(t *testing.T) {
	k, _ := RandomDataKey()
	s := k.Seal("+15555550123", "rxa_1")
	if p, err := k.Open(s, "rxa_1"); err != nil || p != "+15555550123" {
		t.Fatal(p, err)
	}
	if _, err := k.Open(s, "rxa_2"); err == nil {
		t.Fatal("wrong ad opened")
	}
	if k.IPHash("1.2.3.4") == k.IPHash("1.2.3.5") || len(k.IPHash("1.2.3.4")) != 16 {
		t.Fatal("ip hash")
	}
}
