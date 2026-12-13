package rarxai

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Store-signed documents (SPEC §7.6, §7.7, §8.2, §9.4). The store (ra-core) holds one Ed25519 "store key";
// launchers pin its public half the same way they pin the developer-CA roots. Two documents are signed
// with it, each with its own domain-separation prefix so one can never be replayed as the other:
//
//   - a ReviewReceipt: "the store reviewed and approved exactly this build" (appId, version, build,
//     payloadRoot, approved services). The launcher installs a store build only with a receipt for that
//     exact payloadRoot, so a developer-signed package that was never approved, or was changed after
//     approval, does not install.
//   - a StatusTicket: a short-lived list of revoked certificates, builds and apps (the kill switch). The
//     launcher refuses to install or start anything on it.
//
// This is not COSE (DEVIATIONS.md): it is canonical JSON (encoding/json of a fixed struct) signed with
// Ed25519, carried as base64 so the signed bytes travel unchanged.

const (
	receiptDomain = "RARXAI-RECEIPT-v1\x00"
	statusDomain  = "RARXAI-STATUS-v1\x00"

	// StatusTicketTTL is how long a status ticket is valid (SPEC §7.6 proposal: 6 h).
	StatusTicketTTL = 6 * time.Hour
	// StatusOfflineGrace is how long after a ticket expires a launcher keeps trusting it (SPEC §7.6: 7 days).
	StatusOfflineGrace = 7 * 24 * time.Hour
	maxSignedDoc       = 4 << 20
)

// ErrStoreSig wraps every receipt and ticket failure.
var ErrStoreSig = errors.New("store signature rejected")

func ssErr(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrStoreSig, fmt.Sprintf(format, a...))
}

// Signed is a store-signed document on the wire.
type Signed struct {
	Doc string `json:"doc"` // base64 (std) of the canonical JSON
	Key string `json:"key"` // KeyFingerprint of the signing public key
	Sig string `json:"sig"` // base64 (std) of the Ed25519 signature over domain || doc
}

// ReviewReceipt says the store approved one exact build.
type ReviewReceipt struct {
	V           int      `json:"v"`
	AppID       string   `json:"appId"`
	Version     string   `json:"version"`
	Build       int      `json:"build"`
	PayloadRoot string   `json:"payloadRoot"`
	Services    []string `json:"services"`
	Channel     string   `json:"channel"`
	ReviewedMs  int64    `json:"reviewedMs"`
	// Tester marks a receipt for an UNREVIEWED build handed to invited testers (the tester channel). It is
	// signed like the rest, so a launcher can tell a tester build from a reviewed one and never shows it
	// as reviewed. StoreBuild is the store's build id, which the launcher records test sessions against.
	Tester     bool  `json:"tester,omitempty"`
	StoreBuild int64 `json:"storeBuild,omitempty"`
	// AgeRating is the store-confirmed rating of the listing when the receipt was signed (QA B11). The
	// launcher gates on the highest of this, the status ticket's rating and the manifest's own rating.
	AgeRating string `json:"ageRating,omitempty"`
}

// StatusTicket lists what must not be installed or started.
type StatusTicket struct {
	V             int      `json:"v"`
	IssuedMs      int64    `json:"issuedMs"`
	ExpiresMs     int64    `json:"expiresMs"`
	RevokedCerts  []string `json:"revokedCerts"`  // certificate fingerprints (any certificate in a chain)
	RevokedBuilds []string `json:"revokedBuilds"` // payload roots "sha256:<hex>"
	RevokedApps   []string `json:"revokedApps"`   // app ids
	// MegaApps lists the live apps whose developer team holds the Mega license right now. Only these may
	// show a custom splash or skip it; a lapsed license drops off the next ticket.
	MegaApps []string `json:"megaApps,omitempty"`
	// Ratings is the current store-confirmed age rating of every live app rated above "everyone" (QA B11),
	// so a listing raised after install is enforced at the next start.
	Ratings map[string]string `json:"ratings,omitempty"`
	// Suspended lists, per live app, approved services the app may NOT use right now (its team's level
	// dropped below them, or staff pulled them). This is the signed entitlement part of the ticket
	// (docs/SDK_LEVELS.md §3 layer 2): the launcher answers only services that are declared, in the
	// review receipt, and not suspended here.
	Suspended map[string][]string `json:"suspended,omitempty"`
	// PaidApps lists live apps with an install price. The launcher installs and starts them only with a
	// license ticket (LicenseTicket) for the signed-in account that lists them.
	PaidApps []string `json:"paidApps,omitempty"`
}

// IsPaid reports whether the ticket lists the app as paid.
func (t *StatusTicket) IsPaid(appID string) bool {
	if t == nil {
		return false
	}
	for _, a := range t.PaidApps {
		if a == appID {
			return true
		}
	}
	return false
}

// SuspendedFor returns the services suspended for an app.
func (t *StatusTicket) SuspendedFor(appID string) []string {
	if t == nil {
		return nil
	}
	return t.Suspended[appID]
}

// Rating returns the store's current rating for an app ("" = everyone or not listed).
func (t *StatusTicket) Rating(appID string) string {
	if t == nil {
		return ""
	}
	return t.Ratings[appID]
}

var ageRanks = map[string]int{"everyone": 0, "13+": 1, "18+": 2}

// HighestRating returns the strictest of the given age ratings. Empty values are ignored; an unknown
// non-empty value counts as 18+. All empty gives "".
func HighestRating(rs ...string) string {
	best, rank := "", -1
	for _, r := range rs {
		if r == "" {
			continue
		}
		k, ok := ageRanks[r]
		if !ok {
			r, k = "18+", 2
		}
		if k > rank {
			best, rank = r, k
		}
	}
	return best
}

// Mega reports whether the ticket grants the Mega splash rights to the app.
func (t *StatusTicket) Mega(appID string) bool {
	if t == nil {
		return false
	}
	for _, a := range t.MegaApps {
		if a == appID {
			return true
		}
	}
	return false
}

func canon(v interface{}) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func signDoc(domain string, priv ed25519.PrivateKey, v interface{}) (*Signed, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, ssErr("no store key")
	}
	b, err := canon(v)
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(priv, append([]byte(domain), b...))
	return &Signed{Doc: base64.StdEncoding.EncodeToString(b), Key: KeyFingerprint(priv.Public().(ed25519.PublicKey)),
		Sig: base64.StdEncoding.EncodeToString(sig)}, nil
}

// openDoc checks the signature against the pinned keys and decodes the document strictly. The document
// must re-encode to exactly the signed bytes (no unknown or duplicate fields can hide in it).
func openDoc(domain string, pins []ed25519.PublicKey, s *Signed, out interface{}) error {
	if s == nil || len(s.Doc) > maxSignedDoc || len(s.Sig) > 200 {
		return ssErr("missing or oversized document")
	}
	var key ed25519.PublicKey
	for _, p := range pins {
		if len(p) == ed25519.PublicKeySize && KeyFingerprint(p) == s.Key {
			key = p
		}
	}
	if key == nil {
		return ssErr("signed by a key this launcher does not pin")
	}
	b, err := base64.StdEncoding.DecodeString(s.Doc)
	if err != nil {
		return ssErr("document is not base64")
	}
	sig, err := base64.StdEncoding.DecodeString(s.Sig)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return ssErr("bad signature encoding")
	}
	if !ed25519.Verify(key, append([]byte(domain), b...), sig) {
		return ssErr("bad signature")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return ssErr("document does not parse: %v", err)
	}
	again, err := canon(out)
	if err != nil || !bytes.Equal(again, b) {
		return ssErr("document is not canonical")
	}
	return nil
}

// SignReceipt signs a review receipt. Services are sorted so the bytes are stable.
func SignReceipt(priv ed25519.PrivateKey, r ReviewReceipt) (*Signed, error) {
	r.V = 1
	if r.Services == nil {
		r.Services = []string{}
	}
	r.Services = append([]string(nil), r.Services...)
	sort.Strings(r.Services)
	if !hashRe.MatchString(r.PayloadRoot) || r.AppID == "" || r.Build < 0 {
		return nil, ssErr("incomplete receipt")
	}
	return signDoc(receiptDomain, priv, &r)
}

// VerifyReceipt checks a receipt and that it is for exactly this manifest (app, version, build and payload
// root). It returns the receipt so the caller can see the approved services.
func VerifyReceipt(pins []ed25519.PublicKey, s *Signed, m *Manifest) (*ReviewReceipt, error) {
	var r ReviewReceipt
	if err := openDoc(receiptDomain, pins, s, &r); err != nil {
		return nil, err
	}
	if r.V != 1 {
		return nil, ssErr("unknown receipt version %d", r.V)
	}
	if m == nil {
		return nil, ssErr("no manifest")
	}
	switch {
	case r.AppID != m.AppID:
		return nil, ssErr("receipt is for app %q, package is %q", r.AppID, m.AppID)
	case r.PayloadRoot != m.Integrity.PayloadRoot:
		return nil, ssErr("receipt is for a different build of %s (payload changed after review)", m.AppID)
	case r.Build != m.Build || r.Version != m.Version:
		return nil, ssErr("receipt is for %s build %d, package is %s build %d", r.Version, r.Build, m.Version, m.Build)
	}
	return &r, nil
}

// SignStatus signs a status ticket. Lists are sorted and de-duplicated.
func SignStatus(priv ed25519.PrivateKey, t StatusTicket) (*Signed, error) {
	t.V = 1
	t.RevokedCerts, t.RevokedBuilds, t.RevokedApps = uniq(t.RevokedCerts), uniq(t.RevokedBuilds), uniq(t.RevokedApps)
	if t.ExpiresMs <= t.IssuedMs {
		return nil, ssErr("ticket expires before it is issued")
	}
	return signDoc(statusDomain, priv, &t)
}

// VerifyStatus checks a ticket's signature. It does not judge freshness; see StatusTicket.Fresh.
func VerifyStatus(pins []ed25519.PublicKey, s *Signed) (*StatusTicket, error) {
	var t StatusTicket
	if err := openDoc(statusDomain, pins, s, &t); err != nil {
		return nil, err
	}
	if t.V != 1 || t.ExpiresMs <= t.IssuedMs {
		return nil, ssErr("bad ticket header")
	}
	return &t, nil
}

// Fresh reports whether the ticket is within its life, and whether it is still inside the offline grace.
func (t *StatusTicket) Fresh(now time.Time) (valid, inGrace bool) {
	ms := now.UnixMilli()
	return ms < t.ExpiresMs, ms < t.ExpiresMs+StatusOfflineGrace.Milliseconds()
}

// RevokedReason returns why something is revoked, or "" if it is not. Any certificate fingerprint in the
// chain counts.
func (t *StatusTicket) RevokedReason(appID, payloadRoot string, certFPs []string) string {
	if t == nil {
		return ""
	}
	has := func(l []string, v string) bool {
		i := sort.SearchStrings(l, v)
		return v != "" && i < len(l) && l[i] == v
	}
	if has(t.RevokedApps, appID) {
		return "the store has revoked this app"
	}
	if has(t.RevokedBuilds, payloadRoot) {
		return "the store has revoked this build"
	}
	for _, fp := range certFPs {
		if has(t.RevokedCerts, fp) {
			return "the store has revoked the developer certificate that signed this app"
		}
	}
	return ""
}

func uniq(l []string) []string {
	out := make([]string, 0, len(l))
	seen := map[string]bool{}
	for _, v := range l {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}
