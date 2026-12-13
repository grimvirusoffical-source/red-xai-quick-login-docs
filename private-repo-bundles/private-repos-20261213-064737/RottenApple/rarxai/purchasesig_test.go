package rarxai

import (
	"crypto/ed25519"
	"testing"
)

func TestPurchaseAndLicenseDocs(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	pub2, _, _ := ed25519.GenerateKey(nil)
	pins := []ed25519.PublicKey{pub}

	if _, err := SignPurchase(priv, PurchaseReceipt{AppID: "a.b"}); err == nil {
		t.Fatal("signed an incomplete receipt")
	}
	s, err := SignPurchase(priv, PurchaseReceipt{Order: 7, AppID: "com.x.game", Product: "gems", Kind: "consumable", User: "u_1", AmountCents: 199})
	if err != nil {
		t.Fatal(err)
	}
	r, err := VerifyPurchase(pins, s)
	if err != nil || r.Order != 7 || r.V != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := VerifyPurchase([]ed25519.PublicKey{pub2}, s); err == nil {
		t.Fatal("verified under the wrong key")
	}
	// domain separation: a purchase receipt is not a license ticket, a review receipt or a status ticket
	if _, err := VerifyLicense(pins, s); err == nil {
		t.Fatal("purchase receipt accepted as a license")
	}
	if _, err := VerifyStatus(pins, s); err == nil {
		t.Fatal("purchase receipt accepted as a status ticket")
	}

	if _, err := SignLicense(priv, LicenseTicket{Account: "a", IssuedMs: 10, ExpiresMs: 10}); err == nil {
		t.Fatal("signed a ticket that is already expired")
	}
	ls, err := SignLicense(priv, LicenseTicket{Account: "acct", IssuedMs: 1000, ExpiresMs: 5000, Apps: []string{"z.app", "a.app", "z.app"}})
	if err != nil {
		t.Fatal(err)
	}
	lt, err := VerifyLicense(pins, ls)
	if err != nil {
		t.Fatal(err)
	}
	if !lt.Has("a.app") || !lt.Has("z.app") || lt.Has("m.app") || len(lt.Apps) != 2 {
		t.Fatalf("%+v", lt)
	}
	if !lt.Valid(2000) || lt.Valid(5000) || lt.Valid(-400000) {
		t.Fatal("validity window")
	}
	if _, err := VerifyPurchase(pins, ls); err == nil {
		t.Fatal("license accepted as a purchase receipt")
	}
	var nilT *LicenseTicket
	if nilT.Has("a") || nilT.Valid(1) {
		t.Fatal("nil ticket")
	}
	st := StatusTicket{PaidApps: []string{"p.app"}}
	if !st.IsPaid("p.app") || st.IsPaid("q.app") {
		t.Fatal("IsPaid")
	}
}
