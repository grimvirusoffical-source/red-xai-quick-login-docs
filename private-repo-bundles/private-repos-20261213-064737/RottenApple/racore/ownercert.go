package racore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"rottenapple/rarxai"
)

// Store-owner signing certificates and keys (Josh, 2026-10-19: "generate a certificate with all perms and never
// expires then save it to my accounts database entry").
//
// `ra-core dev-provision --lifetime-mega` turns on the owner certificate policy for an allowlisted owner
// (account flag owner_cert_lifetime, owner-audited). It cannot sign a certificate itself: a certificate is for a
// signing public key, and that key is made on the owner's Mac by `rottencore devhub-pair` and never leaves it
// (Keychain). When that device asks for its certificate (POST /v1/devhub/certs, the normal paired-device flow),
// the store issues the owner certificate:
//   - notAfter 9999-12-31T23:59:59Z (OwnerCertNotAfter), the latest the format and every verifier accept: the
//     field is a required integer (unix seconds) checked as now <= notAfter by ra-core (rarxai.VerifyChain),
//     RottenCore (core.VerifyCertChain) and the launcher, so there is no "null = never". It is still subject to
//     revocation (GET /v1/status lists its fingerprint) and still needs a valid issuing CA and root above it;
//   - every platform the device may sign under the platform rule (a Mac: ios, linux, macos, web; a Windows PC:
//     android, linux, web, windows). The certificate format has no other permission bits: Mega, licences,
//     unlimited free uploads, SDK and review exemptions are account rights (lifetime grants and the owner and
//     admin roles), checked live at upload, so they never go stale in a certificate;
//   - it is saved on the owner's account record (Account.OwnerCerts: the exact certificate JSON, serial,
//     fingerprint, device, platforms, public key). A certificate is public. The private key is never sent to,
//     or stored by, the store.
//
// One active owner certificate per device: asking again with the same signing key returns the saved certificate
// (a re-run of devhub-pair after a lost bundle); a different key is refused until the old certificate is revoked
// (remove the device, or revoke the fingerprint in the owner panel). After the issuing CA is rotated, the saved
// certificate no longer chains to the current CA: the next request with the same key gets a new owner certificate
// from the current CA (status reissued_ca_rotation), saved next to the old one; a different key is not refused.
// Every response says whether it is an owner certificate (ownerCert, and ownerCertReason when it is not).

// OwnerCertNotAfter is 9999-12-31T23:59:59Z in unix seconds: an owner certificate's notAfter ("never expires").
const OwnerCertNotAfter int64 = 253402300799

const (
	flagOwnerCertLifetime   = "owner_cert_lifetime" // dev-provision --lifetime-mega: owner certificates never expire
	KeyOriginOwnerProvision = "owner-provision"
)

// OwnerCert is an owner certificate saved on the account record (box entry "OwnerCert", id = the IssuedCert id).
type OwnerCert struct {
	ID          int64    `rx:",id" json:"id"`
	Serial      string   `rx:"Serial" json:"serial"`
	Fingerprint string   `rx:"Fingerprint" json:"fingerprint"`
	DeviceFP    string   `rx:"DeviceFp" json:"deviceFingerprint"`
	Platform    string   `rx:"Platform" json:"platform"`
	Platforms   []string `rx:"Platforms" json:"platforms"`
	PublicKey   string   `rx:"PublicKey" json:"publicKey"` // the signing PUBLIC key, hex
	NotAfter    int64    `rx:"NotAfter" json:"notAfter"`   // unix seconds; OwnerCertNotAfter
	IssuedMs    int64    `rx:"IssuedMs" json:"issuedMs"`
	Cert        string   `rx:"Cert" json:"certificate"` // the exact certificate JSON (public)
	// Issuer is the KeyFingerprint of the issuing CA key that signed it (QA L-c): after a CA rotation the saved
	// certificate no longer chains to the current issuing CA, so it is re-issued on the same signing key.
	Issuer string `rx:"Issuer" json:"issuer"`
}

// issuer is the saved certificate's issuing-key fingerprint (from the certificate JSON for older records).
func (c *OwnerCert) issuer() string {
	if c.Issuer != "" {
		return c.Issuer
	}
	var cert rarxai.Cert
	if json.Unmarshal([]byte(c.Cert), &cert) != nil {
		return ""
	}
	return cert.Issuer
}

// Reasons a certificate request is not an owner certificate (CertIssued.OwnerCertReason, QA L-e).
const (
	ownerReasonRole      = "not a store owner"
	ownerReasonAllowlist = "not on the owner allowlist"
	ownerReasonFlag      = "owner certificate policy not enabled (ra-core dev-provision --lifetime-mega)"
	ownerReasonTeam      = "not the owner's own individual developer account"
	ownerReasonDevice    = "the device was registered by another account"
	ownerReasonLifetime  = "no lifetime Mega grant for this owner"
)

// ownerCertPolicyLocked reports whether a certificate for holder's key on device d of team t is an owner
// certificate: an allowlisted owner with the policy flag and this owner's own lifetime Mega grant, asking for his
// own individual developer account, from a device he registered himself. When it is not, reason says why (the
// request still gets an ordinary certificate). Callers hold s.mu.
func (s *Service) ownerCertPolicyLocked(ctx context.Context, holder *Account, t *Team, d *DevDevice) (bool, string, error) {
	switch {
	case !holder.HasRole(RoleOwner):
		return false, ownerReasonRole, nil
	case !s.onAllowlist(holder.Email):
		return false, ownerReasonAllowlist, nil
	case !contains(holder.Flags, flagOwnerCertLifetime):
		return false, ownerReasonFlag, nil
	case t.Kind != "individual" || t.OwnerAccount != holder.ID:
		return false, ownerReasonTeam, nil
	case d.Account != holder.ID:
		return false, ownerReasonDevice, nil
	}
	var e Entitlement
	ok, err := s.get(ctx, fCommerce, "Entitlement", entID(lifetimeSourceFor(holder.ID), EntDevMega), &e)
	if err != nil {
		return false, "", err
	}
	if !ok || e.Account != holder.ID || e.EndsMs != 0 || !e.activeAt(s.nowMs()) {
		return false, ownerReasonLifetime, nil
	}
	return true, "", nil
}

// activeOwnerCert is holder's unrevoked owner certificate for the device that chains to the current issuing CA
// (issuerFP), or nil. A certificate from an earlier issuing CA does not count (QA L-c): stale is set to the
// newest such certificate so the caller can re-issue on the same key.
func (s *Service) activeOwnerCert(holder *Account, deviceFP, issuerFP string) (cur, stale *OwnerCert) {
	for i := range holder.OwnerCerts {
		c := &holder.OwnerCerts[i]
		if c.DeviceFP != deviceFP || s.revoked(c.Fingerprint) {
			continue
		}
		if c.issuer() == issuerFP {
			return c, nil
		}
		stale = c
	}
	return nil, stale
}

// savedOwnerCert answers a repeated request for the same key with the certificate saved on the account.
func (s *Service) savedOwnerCert(c *OwnerCert) (*CertIssued, error) {
	var cert rarxai.Cert
	if err := json.Unmarshal([]byte(c.Cert), &cert); err != nil {
		return nil, err
	}
	if cert.Fingerprint() != c.Fingerprint {
		return nil, aerr(500, "owner_cert_corrupt", "the saved owner certificate does not match its fingerprint")
	}
	chain := append([]rarxai.Cert{cert}, s.cfg.CertIssuerChain...)
	return &CertIssued{Certificate: cert, Chain: chain, Fingerprint: c.Fingerprint, Platforms: cert.Platforms, ExpiresMs: cert.NotAfter * 1000,
		OwnerCert: true, OwnerCertStatus: OwnerCertSaved}, nil
}

// auditOwnerCertLocked writes the owner audit entry for an owner certificate before anything is stored (QA I4).
func (s *Service) auditOwnerCertLocked(ctx context.Context, holder *Account, rec *IssuedCert, cert *rarxai.Cert, status string) error {
	return s.ownerAuditLocked(ctx, holder.ID, SourceOwner, "cert.owner_issue", "account:"+itoa(holder.ID), "", "owner signing certificate (never expires) saved on the account",
		fmt.Sprintf("%s serial=%s device=%s platforms=%s notAfter=%d issuer=%s status=%s", rec.Fingerprint, rec.Serial, rec.DeviceFP, strings.Join(rec.Platforms, ","), cert.NotAfter, cert.Issuer, status))
}

// saveOwnerCertLocked records an issued owner certificate on the account. Callers hold s.mu and have written
// auditOwnerCertLocked first.
func (s *Service) saveOwnerCertLocked(ctx context.Context, holder *Account, rec *IssuedCert, cert *rarxai.Cert, pubHex string) error {
	raw, err := json.Marshal(cert)
	if err != nil {
		return err
	}
	holder.OwnerCerts = append(holder.OwnerCerts, OwnerCert{ID: rec.ID, Serial: rec.Serial, Fingerprint: rec.Fingerprint, DeviceFP: rec.DeviceFP,
		Platform: rec.Platform, Platforms: append([]string(nil), rec.Platforms...), PublicKey: pubHex, NotAfter: cert.NotAfter, IssuedMs: rec.CreatedMs,
		Cert: string(raw), Issuer: cert.Issuer})
	return s.put(ctx, fAccounts, "Account", holder.ID, holder, nil)
}

// OwnerKeys are the raw secrets dev-provision made. They exist only in this value: the store keeps hashes.
type OwnerKeys struct {
	AccountsKey   string `json:"-"`
	AccountsKeyID int64  `json:"accountsKeyId,omitempty"`
	BuildKey      string `json:"-"`
	BuildKeyID    int64  `json:"buildKeyId,omitempty"`
	Notes         []string
}

// ownerKeysLocked makes this owner's never-expiring Red-XAI Accounts key and/or build key (team scope, every
// app, every service the team has unlocked), linked to the owner account and its individual developer account.
// An active provisioned key of the same kind is kept (no second one): revoke it on the Dev page first to get a
// new one. Only the argon2id hash is stored. Callers hold s.mu.
func (s *Service) ownerKeysLocked(ctx context.Context, a *Account, t *Team, accounts, build bool, operator string) (*OwnerKeys, []string, error) {
	out := &OwnerKeys{}
	var done []string
	recs, err := s.st.List(ctx, fStore, "ApiKey")
	if err != nil {
		return nil, nil, err
	}
	have := map[string]int64{}
	for _, r := range recs {
		var k ApiKey
		if err := DecodeRecord(r.ID, r.Body, &k); err != nil {
			return nil, nil, err
		}
		if k.Account == a.ID && k.Origin == KeyOriginOwnerProvision && k.Status == "active" && (k.ExpiresMs == 0 || k.ExpiresMs > s.nowMs()) {
			have[k.Kind] = k.ID
		}
	}
	type want struct {
		on   bool
		kind string
		in   CreateKeyInput
		dst  *string
		id   *int64
	}
	for _, w := range []want{
		{accounts, KeyKindAccounts, CreateKeyInput{Name: "Owner Red-XAI Accounts key (dev-provision)", Env: "live", Accounts: true, Scope: KeyScopeIndividual, Services: []string{}}, &out.AccountsKey, &out.AccountsKeyID},
		{build, KeyKindBuild, CreateKeyInput{Name: "Owner build key (dev-provision)", Env: "live", Build: true, Scope: KeyScopeTeam}, &out.BuildKey, &out.BuildKeyID},
	} {
		if !w.on {
			continue
		}
		if id, ok := have[w.kind]; ok {
			out.Notes = append(out.Notes, fmt.Sprintf("an active provisioned %s key already exists (key %d); no new one made: revoke it on the Dev page, then run again", w.kind, id))
			continue
		}
		rnd, secret, hash, err := s.mintKeySecret(w.in.Env)
		if err != nil {
			return nil, nil, err
		}
		detail := fmt.Sprintf("%s key for team %d: never expires, scope %s, all apps, %s; only its hash is stored", w.kind, t.ID, w.in.Scope,
			map[bool]string{true: "identity only (no API access)", false: "every service the team has unlocked"}[w.kind == KeyKindAccounts])
		subj := "account:" + itoa(a.ID) + " key:" + w.kind
		if err := s.ownerAuditLocked(ctx, 0, "cli-operator", "key.owner_create", subj, "", operator, "offline dev-provision: "+detail); err != nil {
			return nil, nil, err
		}
		k, err := s.storeKeyLocked(ctx, a.ID, t.ID, w.in, rnd, hash, KeyOriginOwnerProvision)
		if err != nil {
			return nil, nil, err
		}
		if err := s.audit(ctx, a.ID, "key.create", "key:"+itoa(k.ID), 0, fmt.Sprintf("team:%d %s scope=%s kind=%s origin=%s", t.ID, k.Name, k.Scope, k.Kind, k.Origin)); err != nil {
			s.cfg.Logf("audit write failed after owner key create: %v", err)
		}
		*w.dst, *w.id = secret, k.ID
		done = append(done, fmt.Sprintf("key.owner_create %s: key %d (%s)", subj, k.ID, detail))
	}
	return out, done, nil
}

// ownerCertNotAfter is the notAfter time of an owner certificate.
func ownerCertNotAfter() time.Time { return time.Unix(OwnerCertNotAfter, 0).UTC() }
