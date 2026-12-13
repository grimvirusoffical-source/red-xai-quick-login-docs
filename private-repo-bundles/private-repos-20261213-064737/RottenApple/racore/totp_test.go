package racore

import (
	"strings"
	"testing"
	"time"
)

// RFC 6238 Appendix B vectors (8 digits). Each algorithm has its own seed length.
func TestTOTPRFC6238Vectors(t *testing.T) {
	seeds := map[TOTPAlgo]string{
		SHA1:   "12345678901234567890",
		SHA256: "12345678901234567890123456789012",
		SHA512: "1234567890123456789012345678901234567890123456789012345678901234",
	}
	vec := []struct {
		unix                 int64
		sha1, sha256, sha512 string
	}{
		{59, "94287082", "46119246", "90693936"},
		{1111111109, "07081804", "68084774", "25091201"},
		{1111111111, "14050471", "67062674", "99943326"},
		{1234567890, "89005924", "91819424", "93441116"},
		{2000000000, "69279037", "90698825", "38618901"},
		{20000000000, "65353130", "77737706", "47863826"},
	}
	for _, v := range vec {
		tm := time.Unix(v.unix, 0)
		for algo, want := range map[TOTPAlgo]string{SHA1: v.sha1, SHA256: v.sha256, SHA512: v.sha512} {
			if got := TOTP([]byte(seeds[algo]), tm, 30, 8, algo); got != want {
				t.Errorf("t=%d algo=%d: got %s want %s", v.unix, algo, got, want)
			}
		}
	}
}

// RFC 4226 Appendix D HOTP vectors.
func TestHOTPRFC4226Vectors(t *testing.T) {
	want := []string{"755224", "287082", "359152", "969429", "338314", "254676", "287922", "162583", "399871", "520489"}
	for i, w := range want {
		if got := HOTP([]byte("12345678901234567890"), uint64(i), 6, SHA1); got != w {
			t.Errorf("counter %d: got %s want %s", i, got, w)
		}
	}
}

func TestVerifyTOTPWindowAndReplay(t *testing.T) {
	secret, _, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_760_000_010, 0)
	cur := TOTPStep(now, 30)
	code := func(step int64) string { return HOTP(secret, uint64(step), 6, SHA1) }

	step, ok := VerifyTOTP(secret, code(cur), now, 0)
	if !ok || step != cur {
		t.Fatalf("current code rejected: %v %v", step, ok)
	}
	// replay: the same step is refused once recorded
	if _, ok := VerifyTOTP(secret, code(cur), now, cur); ok {
		t.Fatal("replayed code accepted")
	}
	// older code than the last used step is refused
	if _, ok := VerifyTOTP(secret, code(cur-1), now, cur); ok {
		t.Fatal("older code accepted after a newer one was used")
	}
	// one step of drift either way is fine
	if _, ok := VerifyTOTP(secret, code(cur-1), now, 0); !ok {
		t.Fatal("previous step rejected")
	}
	if _, ok := VerifyTOTP(secret, code(cur+1), now, 0); !ok {
		t.Fatal("next step rejected")
	}
	// two steps away is not
	if _, ok := VerifyTOTP(secret, code(cur-2), now, 0); ok {
		t.Fatal("code 2 steps old accepted")
	}
	if _, ok := VerifyTOTP(secret, code(cur+2), now, 0); ok {
		t.Fatal("code 2 steps ahead accepted")
	}
	// malformed input
	for _, bad := range []string{"", "12345", "1234567", "abcdef", "12 456", "١٢٣٤٥٦"} {
		if _, ok := VerifyTOTP(secret, bad, now, 0); ok {
			t.Fatalf("%q accepted", bad)
		}
	}
	// wrong secret
	other, _, _ := NewTOTPSecret()
	if _, ok := VerifyTOTP(other, code(cur), now, 0); ok {
		t.Fatal("code for another secret accepted")
	}
}

func TestOTPAuthURIAndSecretRoundTrip(t *testing.T) {
	raw, b, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeTOTPSecret(strings.ToLower(b[:4] + " " + b[4:]))
	if err != nil || string(got) != string(raw) {
		t.Fatalf("round trip: %v", err)
	}
	u := OTPAuthURI("Rotten Apple", "a@b.c", b)
	if !strings.HasPrefix(u, "otpauth://totp/Rotten%20Apple:a@b.c?") || !strings.Contains(u, "secret="+b) || !strings.Contains(u, "digits=6") {
		t.Fatalf("uri %s", u)
	}
}
