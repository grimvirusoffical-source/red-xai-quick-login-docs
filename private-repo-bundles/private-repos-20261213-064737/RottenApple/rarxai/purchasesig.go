package rarxai

import (
	"crypto/ed25519"
	"sort"
)

// Store-signed documents for money (Core Purchases and paid installs). Same envelope and key as receipts
// and status tickets (Signed, Ed25519 over domain || canonical JSON); different domains, so one kind can
// never be passed off as another.
const (
	purchaseDomain = "RARXAI-PURCHASE-v1\x00"
	licenseDomain  = "RARXAI-LICENSE-v1\x00"
)

// PurchaseReceipt proves one in-app purchase. Developers verify it offline with the store's public key
// (or online with POST /v1/dev/purchases/verify, which also reports refunds). User is a per-app
// pseudonym: the same person has a different id in every app, and it is never the account id.
type PurchaseReceipt struct {
	V           int    `json:"v"`
	Order       int64  `json:"order"`
	AppID       string `json:"appId"`
	Product     string `json:"product"`
	Kind        string `json:"kind"` // consumable | non_consumable | subscription
	User        string `json:"user"`
	AmountCents int64  `json:"amountCents"`
	PurchasedMs int64  `json:"purchasedMs"`
	ExpiresMs   int64  `json:"expiresMs,omitempty"` // subscriptions: end of the paid period
}

// SignPurchase signs a purchase receipt.
func SignPurchase(priv ed25519.PrivateKey, r PurchaseReceipt) (*Signed, error) {
	r.V = 1
	if r.AppID == "" || r.Product == "" || r.Order == 0 || r.User == "" {
		return nil, ssErr("incomplete purchase receipt")
	}
	return signDoc(purchaseDomain, priv, &r)
}

// VerifyPurchase checks a purchase receipt's signature against the pinned store keys.
func VerifyPurchase(pins []ed25519.PublicKey, s *Signed) (*PurchaseReceipt, error) {
	var r PurchaseReceipt
	if err := openDoc(purchaseDomain, pins, s, &r); err != nil {
		return nil, err
	}
	if r.V != 1 {
		return nil, ssErr("unknown purchase receipt version %d", r.V)
	}
	return &r, nil
}

// LicenseTicket lists the paid apps one account may install and run (paid installs). The launcher fetches
// it at sign-in and caches it; a paid app (StatusTicket.PaidApps) installs and starts only while a ticket
// for the signed-in account lists it and has not expired (offline grace = the ticket's lifetime).
type LicenseTicket struct {
	V         int      `json:"v"`
	Account   string   `json:"account"` // opaque per-store account reference
	IssuedMs  int64    `json:"issuedMs"`
	ExpiresMs int64    `json:"expiresMs"`
	Apps      []string `json:"apps"` // app ids the account owns (bought or claimed)
}

// Has reports whether the ticket lists the app.
func (t *LicenseTicket) Has(appID string) bool {
	if t == nil {
		return false
	}
	i := sort.SearchStrings(t.Apps, appID)
	return i < len(t.Apps) && t.Apps[i] == appID
}

// Valid reports whether the ticket is current at nowMs.
func (t *LicenseTicket) Valid(nowMs int64) bool {
	return t != nil && t.IssuedMs <= nowMs+5*60_000 && nowMs < t.ExpiresMs
}

// SignLicense signs a license ticket (apps sorted and de-duplicated).
func SignLicense(priv ed25519.PrivateKey, t LicenseTicket) (*Signed, error) {
	t.V = 1
	t.Apps = uniq(t.Apps)
	if t.Apps == nil {
		t.Apps = []string{}
	}
	if t.Account == "" || t.ExpiresMs <= t.IssuedMs {
		return nil, ssErr("incomplete license ticket")
	}
	return signDoc(licenseDomain, priv, &t)
}

// VerifyLicense checks a license ticket's signature (freshness: Valid).
func VerifyLicense(pins []ed25519.PublicKey, s *Signed) (*LicenseTicket, error) {
	var t LicenseTicket
	if err := openDoc(licenseDomain, pins, s, &t); err != nil {
		return nil, err
	}
	if t.V != 1 {
		return nil, ssErr("unknown license ticket version %d", t.V)
	}
	sort.Strings(t.Apps)
	return &t, nil
}
