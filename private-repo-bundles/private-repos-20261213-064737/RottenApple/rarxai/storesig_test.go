package rarxai

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func storeKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func receiptManifest() *Manifest {
	m := baseManifest("tm_1", "launcher.settings")
	m.Integrity.PayloadRoot = "sha256:" + strings.Repeat("ab", 32)
	return &m
}

func TestReceiptBindsTheExactBuild(t *testing.T) {
	pub, priv := storeKey(t)
	m := receiptManifest()
	s, err := SignReceipt(priv, ReviewReceipt{AppID: m.AppID, Version: m.Version, Build: m.Build, PayloadRoot: m.Integrity.PayloadRoot,
		Services: []string{"launcher.settings"}, Channel: "production", ReviewedMs: 1})
	if err != nil {
		t.Fatal(err)
	}
	r, err := VerifyReceipt([]ed25519.PublicKey{pub}, s, m)
	if err != nil || r.Services[0] != "launcher.settings" {
		t.Fatalf("good receipt refused: %v", err)
	}
	// a different payload, build, version or app is refused
	for name, mut := range map[string]func(*Manifest){
		"payload": func(m *Manifest) { m.Integrity.PayloadRoot = "sha256:" + strings.Repeat("cd", 32) },
		"build":   func(m *Manifest) { m.Build++ },
		"version": func(m *Manifest) { m.Version = "9.9.9" },
		"app":     func(m *Manifest) { m.AppID = "com.other.app" },
	} {
		m2 := receiptManifest()
		mut(m2)
		if _, err := VerifyReceipt([]ed25519.PublicKey{pub}, s, m2); !errors.Is(err, ErrStoreSig) {
			t.Errorf("%s: receipt for another build accepted: %v", name, err)
		}
	}
	// a key that is not pinned, or no pins at all
	other, _ := storeKey(t)
	if _, err := VerifyReceipt([]ed25519.PublicKey{other}, s, m); !errors.Is(err, ErrStoreSig) {
		t.Fatal("receipt from an unpinned key accepted")
	}
	if _, err := VerifyReceipt(nil, s, m); !errors.Is(err, ErrStoreSig) {
		t.Fatal("receipt accepted with no pins")
	}
	// tampered document or signature
	raw, _ := base64.StdEncoding.DecodeString(s.Doc)
	bad := *s
	bad.Doc = base64.StdEncoding.EncodeToString([]byte(strings.Replace(string(raw), `"build":57`, `"build":58`, 1)))
	if _, err := VerifyReceipt([]ed25519.PublicKey{pub}, &bad, m); !errors.Is(err, ErrStoreSig) {
		t.Fatal("edited receipt accepted")
	}
	bad = *s
	bad.Sig = base64.StdEncoding.EncodeToString(make([]byte, 64))
	if _, err := VerifyReceipt([]ed25519.PublicKey{pub}, &bad, m); !errors.Is(err, ErrStoreSig) {
		t.Fatal("zero signature accepted")
	}
	if _, err := VerifyReceipt([]ed25519.PublicKey{pub}, nil, m); !errors.Is(err, ErrStoreSig) {
		t.Fatal("missing receipt accepted")
	}
}

func TestStatusTicketCannotBeUsedAsAReceiptAndViceVersa(t *testing.T) {
	pub, priv := storeKey(t)
	st, err := SignStatus(priv, StatusTicket{IssuedMs: 1, ExpiresMs: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyReceipt([]ed25519.PublicKey{pub}, st, receiptManifest()); !errors.Is(err, ErrStoreSig) {
		t.Fatal("status ticket accepted as a receipt")
	}
	m := receiptManifest()
	rc, _ := SignReceipt(priv, ReviewReceipt{AppID: m.AppID, Version: m.Version, Build: m.Build, PayloadRoot: m.Integrity.PayloadRoot})
	if _, err := VerifyStatus([]ed25519.PublicKey{pub}, rc); !errors.Is(err, ErrStoreSig) {
		t.Fatal("receipt accepted as a status ticket")
	}
}

func TestStatusTicketRevocationAndFreshness(t *testing.T) {
	pub, priv := storeKey(t)
	now := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
	root := "sha256:" + strings.Repeat("11", 32)
	s, err := SignStatus(priv, StatusTicket{IssuedMs: now.UnixMilli(), ExpiresMs: now.Add(StatusTicketTTL).UnixMilli(),
		RevokedCerts: []string{"sha256:cc", "sha256:cc", " "}, RevokedBuilds: []string{root}, RevokedApps: []string{"com.bad.app"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := VerifyStatus([]ed25519.PublicKey{pub}, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(tk.RevokedCerts) != 1 {
		t.Fatalf("lists are not de-duplicated: %v", tk.RevokedCerts)
	}
	if tk.RevokedReason("com.bad.app", "", nil) == "" || tk.RevokedReason("com.ok", root, nil) == "" ||
		tk.RevokedReason("com.ok", "", []string{"sha256:aa", "sha256:cc"}) == "" {
		t.Fatal("revocation not reported")
	}
	if r := tk.RevokedReason("com.ok", "sha256:"+strings.Repeat("22", 32), []string{"sha256:aa"}); r != "" {
		t.Fatalf("clean app reported revoked: %s", r)
	}
	if v, g := tk.Fresh(now.Add(time.Hour)); !v || !g {
		t.Fatal("fresh ticket not fresh")
	}
	if v, g := tk.Fresh(now.Add(StatusTicketTTL + 24*time.Hour)); v || !g {
		t.Fatal("expired ticket should be in the offline grace")
	}
	if _, g := tk.Fresh(now.Add(StatusTicketTTL + StatusOfflineGrace + time.Minute)); g {
		t.Fatal("grace never ends")
	}
	if _, err := SignStatus(priv, StatusTicket{IssuedMs: 5, ExpiresMs: 5}); err == nil {
		t.Fatal("zero-life ticket signed")
	}
	if _, err := SignStatus(nil, StatusTicket{IssuedMs: 1, ExpiresMs: 2}); err == nil {
		t.Fatal("signed without a key")
	}
}

func FuzzOpenSigned(f *testing.F) {
	pub, priv, _ := NewKeyPair()
	s, _ := SignStatus(priv, StatusTicket{IssuedMs: 1, ExpiresMs: 2, RevokedApps: []string{"a"}})
	f.Add(s.Doc, s.Sig)
	f.Add("e30=", "")
	f.Fuzz(func(t *testing.T, doc, sig string) {
		in := &Signed{Doc: doc, Key: KeyFingerprint(pub), Sig: sig}
		if tk, err := VerifyStatus([]ed25519.PublicKey{pub}, in); err == nil && (doc != s.Doc || tk == nil) {
			t.Fatalf("forged ticket accepted")
		}
	})
}

func TestHighestRating(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{{nil, ""}, {[]string{"", ""}, ""}, {[]string{"everyone", ""}, "everyone"}, {[]string{"everyone", "18+", "13+"}, "18+"},
		{[]string{"13+", "everyone"}, "13+"}, {[]string{"weird"}, "18+"}} {
		if got := HighestRating(c.in...); got != c.want {
			t.Errorf("HighestRating(%v) = %q, want %q", c.in, got, c.want)
		}
	}
	var nilTicket *StatusTicket
	if nilTicket.Rating("x") != "" {
		t.Fatal("nil ticket")
	}
}
