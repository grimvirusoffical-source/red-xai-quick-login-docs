package racore

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"rottenapple/devicekey"
	"rottenapple/rarxai"
)

// provisionedOwner runs dev-provision --lifetime-mega with both owner keys for owner@example.com in a dev-hub
// env and returns the owner, a fresh session, the raw keys and the owner's team.
func provisionedOwner(t *testing.T, b *buildEnv) (*Account, *Session, *OwnerKeys, *Team) {
	t.Helper()
	owner, _ := b.owner()
	b.svc.cfg.OwnerAllowlist = []string{"owner@example.com"}
	b.confirmEmail(owner.ID)
	b.clk.Advance(31 * time.Second)
	res, err := b.svc.ProvisionOwner(b.ctx, ProvisionInput{Email: owner.Email, TeamName: "Josh Franklinn", LifetimeMega: true, Operator: testOperator,
		Rxa: rxaFor(owner.Email), Password: testPW, TOTPCode: b.code(owner.ID), AccountsKey: true, BuildKey: true})
	b.must(err)
	if res.Keys == nil || res.Keys.AccountsKey == "" || res.Keys.BuildKey == "" || !res.Status.OwnerCertLifetime {
		t.Fatalf("%+v %+v", res.Status, res.Keys)
	}
	sess, acct := b.login(owner.Email) // roles changed: sign in again
	team, err := b.svc.Team(b.ctx, res.Status.Team.ID)
	b.must(err)
	return acct, sess, res.Keys, team
}

// requestCert asks for a certificate for signing key sk held on device k.
func (b *buildEnv) requestCert(a *KeyAuth, k devicekey.Signer, sp ed25519.PublicKey, sk ed25519.PrivateKey) (*CertIssued, error) {
	b.t.Helper()
	pubHex := hex.EncodeToString(sp)
	p := b.hubProof(a, k, HubPurposeCert, pubHex)
	ksig := ed25519.Sign(sk, HubDeviceMessage(HubPurposeCert, p.Nonce, a.Team.ID, p.Device, pubHex))
	return b.svc.RequestDeviceCert(b.ctx, a, CertRequestIn{HubProof: p, PublicKey: pubHex, KeySignature: base64.StdEncoding.EncodeToString(ksig)})
}

// The owner certificate never expires, carries every platform of the device, is saved on the account record
// (public certificate, serial, fingerprint; never a private key) and is still revocable.
func TestOwnerCertNeverExpiresSavedRevocable(t *testing.T) {
	spub, spriv, _ := ed25519.GenerateKey(nil)
	b := newDevHubEnv(t, func(c *Config) { c.StoreKey = spriv })
	owner, sess, keys, team := provisionedOwner(t, b)
	ak, err := b.svc.AuthenticateKey(b.ctx, keys.BuildKey, "5.5.5.9")
	b.must(err)
	if ak.Key.Kind != KeyKindBuild || ak.Key.ExpiresMs != 0 || ak.Key.Scope != KeyScopeTeam || !ak.Key.AllServices || len(ak.Key.Apps) != 0 || ak.Team.ID != team.ID || ak.Account.ID != owner.ID {
		t.Fatalf("build key %+v", ak.Key)
	}
	mac, macDev := b.pair(owner, sess, rarxai.DeviceMac)
	sp, sk, _ := rarxai.NewKeyPair()
	c, err := b.requestCert(ak, mac, sp, sk)
	b.must(err)
	leaf := c.Certificate
	sub := rxaFor(owner.Email).ID
	if leaf.NotAfter != OwnerCertNotAfter || c.ExpiresMs != OwnerCertNotAfter*1000 || time.Unix(leaf.NotAfter, 0).UTC().Format(time.RFC3339) != "9999-12-31T23:59:59Z" {
		t.Fatalf("notAfter %d", leaf.NotAfter)
	}
	// every platform a Mac may sign under the platform rule; bound to the device; subject from Red-XAI Accounts
	if strings.Join(leaf.Platforms, ",") != "ios,linux,macos,web" || leaf.Device != macDev.Fingerprint || leaf.Kind != rarxai.KindDeveloper ||
		leaf.Subject != (rarxai.Subject{Name: "Josh Franklinn", TeamID: sub, DevID: sub}) || string(leaf.PublicKey) != string(sp) {
		t.Fatalf("leaf %+v", leaf)
	}
	// verifies now, in 50 years and on the last second of 9999; not after it
	pol := func(at time.Time) rarxai.ChainPolicy {
		return rarxai.ChainPolicy{Roots: b.svc.cfg.Roots, Now: at, Revoked: b.svc.revoked}
	}
	for _, at := range []time.Time{b.clk.Now(), b.clk.Now().AddDate(50, 0, 0), time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)} {
		if _, err := rarxai.VerifyChain(c.Chain, pol(at)); err != nil {
			t.Fatalf("at %s: %v", at, err)
		}
	}
	if _, err := rarxai.VerifyChain(c.Chain, pol(time.Date(10000, 1, 1, 0, 0, 1, 0, time.UTC))); err == nil {
		t.Fatal("verified after notAfter")
	}
	// saved on the account record
	acct, err := b.svc.Account(b.ctx, owner.ID)
	b.must(err)
	if len(acct.OwnerCerts) != 1 {
		t.Fatalf("owner certs %+v", acct.OwnerCerts)
	}
	oc := acct.OwnerCerts[0]
	var saved rarxai.Cert
	b.must(json.Unmarshal([]byte(oc.Cert), &saved))
	if oc.Fingerprint != c.Fingerprint || saved.Fingerprint() != c.Fingerprint || oc.Serial != leaf.Serial || oc.NotAfter != OwnerCertNotAfter ||
		oc.DeviceFP != macDev.Fingerprint || oc.PublicKey != hex.EncodeToString(sp) || strings.Join(oc.Platforms, ",") != "ios,linux,macos,web" {
		t.Fatalf("saved %+v", oc)
	}
	// the record holds no private key (signing key or device key) in any form
	for k, txt := range b.st.Dump() {
		for _, secret := range []string{hex.EncodeToString(sk), base64.StdEncoding.EncodeToString(sk), hex.EncodeToString(sk.Seed()), base64.StdEncoding.EncodeToString(sk.Seed())} {
			if strings.Contains(txt, secret) {
				t.Fatalf("private key material stored in %s", k)
			}
		}
	}
	// the same key again: the saved certificate; another key for this device: refused while the first is valid
	again, err := b.requestCert(ak, mac, sp, sk)
	b.must(err)
	if again.Fingerprint != c.Fingerprint {
		t.Fatal("a repeated request must return the saved owner certificate")
	}
	sp2, sk2, _ := rarxai.NewKeyPair()
	_, err = b.requestCert(ak, mac, sp2, sk2)
	wantCode(t, err, 409, "owner_cert_exists")
	if acct, _ := b.svc.Account(b.ctx, owner.ID); len(acct.OwnerCerts) != 1 {
		t.Fatal("no second owner certificate")
	}
	// it signs and uploads (owner's team)
	lead := b.team
	b.team = team
	res, err := b.uploadFrom(ak, mac, b.pkgSigned("com.owner.app", 1, nil, nil, c.Chain, sk))
	b.must(err)
	if res.Build.CertFingerprint != c.Fingerprint {
		t.Fatal("build records the owner certificate")
	}
	// status: listed on the account, not revoked
	st, err := b.svc.OpsAccountStatus(b.ctx, owner.Email)
	b.must(err)
	if len(st.OwnerCerts) != 1 || st.OwnerCerts[0].NotAfter != "9999-12-31T23:59:59Z" || st.OwnerCerts[0].Revoked || st.OwnerCerts[0].Fingerprint != c.Fingerprint {
		t.Fatalf("status %+v", st.OwnerCerts)
	}

	// revocation still works on a never-expiring certificate
	_, err = b.svc.Revoke(b.ctx, owner.ID, "", RevokeCert, c.Fingerprint, "test: owner certificate revoked")
	b.must(err)
	if !b.svc.revoked(c.Fingerprint) {
		t.Fatal("not revoked")
	}
	if _, err := rarxai.VerifyChain(c.Chain, pol(b.clk.Now())); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("revoked chain verified: %v", err)
	}
	signed, err := b.svc.StatusTicket(b.ctx)
	b.must(err)
	tk, err := rarxai.VerifyStatus([]ed25519.PublicKey{spub}, signed)
	b.must(err)
	if !contains(tk.RevokedCerts, c.Fingerprint) || tk.RevokedReason("com.owner.app", res.Build.PayloadRoot, []string{c.Fingerprint}) == "" {
		t.Fatalf("status ticket %+v", tk.RevokedCerts)
	}
	_, err = b.uploadFrom(ak, mac, b.pkgSigned("com.owner.app", 2, nil, nil, c.Chain, sk))
	wantCode(t, err, 422, "bad_certificate")
	if st, _ := b.svc.OpsAccountStatus(b.ctx, owner.Email); !st.OwnerCerts[0].Revoked {
		t.Fatal("status must show the owner certificate revoked")
	}
	// after revocation a new owner certificate can be issued for this device (new key)
	c2, err := b.requestCert(ak, mac, sp2, sk2)
	b.must(err)
	if c2.Certificate.NotAfter != OwnerCertNotAfter || c2.Fingerprint == c.Fingerprint {
		t.Fatalf("reissue %+v", c2.Certificate)
	}
	// removing the device revokes its owner certificate as well
	b.fresh(sess)
	b.must(b.svc.RevokeDevice(b.ctx, owner, sess, macDev.ID))
	if !b.svc.revoked(c2.Fingerprint) {
		t.Fatal("device removal must revoke the owner certificate")
	}
	b.team = lead

	// nobody else gets one: the lead developer's certificate keeps its normal lifetime
	other, _ := b.pair(b.lead, b.sess, rarxai.DeviceMac)
	oc2, _, err := b.devCert(b.auth, other)
	b.must(err)
	if oc2.Certificate.NotAfter == OwnerCertNotAfter || oc2.Certificate.NotAfter > b.clk.Now().AddDate(3, 0, 0).Unix() {
		t.Fatalf("non-owner cert notAfter %d", oc2.Certificate.NotAfter)
	}
}

// Without the policy (no --lifetime-mega, or the owner left the allowlist) an owner gets an ordinary
// certificate; on a Windows PC the owner certificate carries the Windows targets only (platform rule).
func TestOwnerCertPolicyGates(t *testing.T) {
	b := newDevHubEnv(t)
	owner, sess, keys, _ := provisionedOwner(t, b)
	ak, err := b.svc.AuthenticateKey(b.ctx, keys.BuildKey, "5.5.5.9")
	b.must(err)
	win, _ := b.pair(owner, sess, rarxai.DeviceWindows)
	sp, sk, _ := rarxai.NewKeyPair()
	c, err := b.requestCert(ak, win, sp, sk)
	b.must(err)
	if c.Certificate.NotAfter != OwnerCertNotAfter || strings.Join(c.Platforms, ",") != "android,linux,web,windows" || !c.OwnerCert || c.OwnerCertReason != "" || c.OwnerCertStatus != OwnerCertIssued {
		t.Fatalf("windows owner cert %+v", c)
	}
	// an ordinary developer is told why there is no owner certificate
	mac, _ := b.pair(b.lead, b.sess, rarxai.DeviceMac)
	sp2, sk2, _ := rarxai.NewKeyPair()
	lc, err := b.requestCert(b.auth, mac, sp2, sk2)
	b.must(err)
	if lc.OwnerCert || lc.OwnerCertReason != ownerReasonRole || lc.Certificate.NotAfter == OwnerCertNotAfter {
		t.Fatalf("ordinary developer %+v", lc)
	}
}

// QA L-d (f70e34f): each gate of the owner policy, alone, turns an owner certificate into an ordinary one with
// ownerCert:false and its reason (QA L-e), and nothing is saved. Each case starts from a fully eligible owner
// and a positive control, so dropping any one check from ownerCertPolicyLocked fails its case.
func TestOwnerCertPolicyEachGate(t *testing.T) {
	edit := func(b *buildEnv, fn func()) {
		b.svc.mu.Lock()
		defer b.svc.mu.Unlock()
		fn()
	}
	editAcct := func(b *buildEnv, id int64, fn func(a *Account)) {
		edit(b, func() {
			a, err := b.svc.loadAccount(b.ctx, id)
			b.must(err)
			fn(a)
			b.must(b.svc.put(b.ctx, fAccounts, "Account", a.ID, a, nil))
		})
	}
	editEnt := func(b *buildEnv, owner *Account, fn func(e *Entitlement)) {
		edit(b, func() {
			var e Entitlement
			ok, err := b.svc.get(b.ctx, fCommerce, "Entitlement", entID(lifetimeSourceFor(owner.ID), EntDevMega), &e)
			b.must(err)
			if !ok {
				b.t.Fatal("no lifetime Mega grant")
			}
			fn(&e)
			b.must(b.svc.put(b.ctx, fCommerce, "Entitlement", e.ID, &e, nil))
		})
	}
	cases := []struct {
		name, reason string
		mutate       func(b *buildEnv, owner *Account, team *Team, dev *DevDevice)
	}{
		{"owner role", ownerReasonRole, func(b *buildEnv, o *Account, _ *Team, _ *DevDevice) {
			editAcct(b, o.ID, func(a *Account) {
				var keep []string
				for _, r := range a.Roles {
					if r != RoleOwner {
						keep = append(keep, r)
					}
				}
				a.Roles = keep
			})
		}},
		{"allowlist", ownerReasonAllowlist, func(b *buildEnv, _ *Account, _ *Team, _ *DevDevice) {
			b.svc.cfg.OwnerAllowlist = []string{"someone@example.com"}
		}},
		{"flag", ownerReasonFlag, func(b *buildEnv, o *Account, _ *Team, _ *DevDevice) {
			editAcct(b, o.ID, func(a *Account) {
				var keep []string
				for _, f := range a.Flags {
					if f != flagOwnerCertLifetime {
						keep = append(keep, f)
					}
				}
				a.Flags = keep
			})
		}},
		{"individual kind", ownerReasonTeam, func(b *buildEnv, _ *Account, tm *Team, _ *DevDevice) {
			edit(b, func() {
				x, err := b.svc.Team(b.ctx, tm.ID)
				b.must(err)
				x.Kind = "team"
				b.must(b.svc.put(b.ctx, fStore, "Team", x.ID, x, nil))
			})
		}},
		{"team owner", ownerReasonTeam, func(b *buildEnv, _ *Account, tm *Team, _ *DevDevice) {
			edit(b, func() {
				x, err := b.svc.Team(b.ctx, tm.ID)
				b.must(err)
				x.OwnerAccount = b.lead.ID // an individual account owned by someone else
				b.must(b.svc.put(b.ctx, fStore, "Team", x.ID, x, nil))
			})
		}},
		{"own device", ownerReasonDevice, func(b *buildEnv, _ *Account, _ *Team, d *DevDevice) {
			edit(b, func() {
				var x DevDevice
				ok, err := b.svc.get(b.ctx, fStore, "Device", d.ID, &x)
				b.must(err)
				if !ok {
					b.t.Fatal("no device")
				}
				x.Account = b.lead.ID // registered by someone else (the individual account has one seat, so set directly)
				b.must(b.svc.put(b.ctx, fStore, "Device", x.ID, &x, nil))
			})
		}},
		{"lifetime EndsMs==0", ownerReasonLifetime, func(b *buildEnv, o *Account, _ *Team, _ *DevDevice) {
			editEnt(b, o, func(e *Entitlement) { e.EndsMs = b.clk.Now().AddDate(1, 0, 0).UnixMilli() }) // active, but not lifetime
		}},
		{"lifetime account", ownerReasonLifetime, func(b *buildEnv, o *Account, _ *Team, _ *DevDevice) {
			editEnt(b, o, func(e *Entitlement) { e.Account = b.lead.ID })
		}},
		{"lifetime active", ownerReasonLifetime, func(b *buildEnv, o *Account, _ *Team, _ *DevDevice) {
			editEnt(b, o, func(e *Entitlement) { e.RevokedMs = b.clk.Now().UnixMilli() })
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := newDevHubEnv(t)
			owner, sess, keys, team := provisionedOwner(t, b)
			ak, err := b.svc.AuthenticateKey(b.ctx, keys.BuildKey, "5.5.5.9")
			b.must(err)
			// positive control: this owner, unmodified, gets an owner certificate on a Windows PC
			win, _ := b.pair(owner, sess, rarxai.DeviceWindows)
			wp, wk, _ := rarxai.NewKeyPair()
			ctl, err := b.requestCert(ak, win, wp, wk)
			b.must(err)
			if !ctl.OwnerCert || ctl.Certificate.NotAfter != OwnerCertNotAfter {
				t.Fatalf("control %+v", ctl)
			}
			mac, macDev := b.pair(owner, sess, rarxai.DeviceMac)
			tc.mutate(b, owner, team, macDev)
			ak, err = b.svc.AuthenticateKey(b.ctx, keys.BuildKey, "5.5.5.9")
			b.must(err)
			sp, sk, _ := rarxai.NewKeyPair()
			c, err := b.requestCert(ak, mac, sp, sk)
			b.must(err)
			if c.OwnerCert || c.OwnerCertReason != tc.reason || c.OwnerCertStatus != "" || c.Certificate.NotAfter == OwnerCertNotAfter || c.ExpiresMs >= OwnerCertNotAfter*1000 {
				t.Fatalf("%s: %+v (notAfter %d)", tc.name, c, c.Certificate.NotAfter)
			}
			if acct, _ := b.svc.Account(b.ctx, owner.ID); len(acct.OwnerCerts) != 1 || acct.OwnerCerts[0].Fingerprint != ctl.Fingerprint {
				t.Fatalf("%s: only the control is saved: %d", tc.name, len(acct.OwnerCerts))
			}
		})
	}
}

// QA L-c (f70e34f): after the issuing CA is rotated, the saved owner certificate no longer chains to the current
// issuing CA; the same key gets a new owner certificate from the current CA, saved next to the old one.
func TestOwnerCertReissuedAfterCARotation(t *testing.T) {
	b := newDevHubEnv(t)
	owner, sess, keys, _ := provisionedOwner(t, b)
	ak, err := b.svc.AuthenticateKey(b.ctx, keys.BuildKey, "5.5.5.9")
	b.must(err)
	mac, _ := b.pair(owner, sess, rarxai.DeviceMac)
	now := b.clk.Now()
	issuing := func(name string) (ed25519.PrivateKey, rarxai.Cert) {
		ip, ik, _ := rarxai.NewKeyPair()
		ca := &rarxai.Cert{Serial: name, Kind: rarxai.KindCA, Subject: rarxai.Subject{Name: name}, PublicKey: ip,
			NotBefore: now.Add(-time.Hour).Unix(), NotAfter: now.AddDate(5, 0, 0).Unix(), Test: true}
		b.must(ca.Sign(b.rootPriv))
		return ik, *ca
	}
	k1, ca1 := issuing("issuing-1")
	b.svc.cfg.CertIssuer, b.svc.cfg.CertIssuerChain = k1, []rarxai.Cert{ca1}
	sp, sk, _ := rarxai.NewKeyPair()
	c1, err := b.requestCert(ak, mac, sp, sk)
	b.must(err)
	pol := rarxai.ChainPolicy{Roots: b.svc.cfg.Roots, Now: now, Revoked: b.svc.revoked}
	if _, err := rarxai.VerifyChain(c1.Chain, pol); err != nil || c1.OwnerCertStatus != OwnerCertIssued {
		t.Fatalf("%v %s", err, c1.OwnerCertStatus)
	}
	k2, ca2 := issuing("issuing-2")
	b.svc.cfg.CertIssuer, b.svc.cfg.CertIssuerChain = k2, []rarxai.Cert{ca2}
	c2, err := b.requestCert(ak, mac, sp, sk)
	b.must(err)
	if c2.Fingerprint == c1.Fingerprint || c2.OwnerCertStatus != OwnerCertReissuedCA || !c2.OwnerCert || c2.Certificate.NotAfter != OwnerCertNotAfter ||
		c2.Certificate.Issuer != rarxai.KeyFingerprint(k2.Public().(ed25519.PublicKey)) || string(c2.Certificate.PublicKey) != string(sp) {
		t.Fatalf("reissue %+v", c2)
	}
	if _, err := rarxai.VerifyChain(c2.Chain, pol); err != nil {
		t.Fatalf("the reissued chain must verify: %v", err)
	}
	acct, _ := b.svc.Account(b.ctx, owner.ID)
	if len(acct.OwnerCerts) != 2 || acct.OwnerCerts[1].Issuer != c2.Certificate.Issuer {
		t.Fatalf("saved %+v", acct.OwnerCerts)
	}
	// asking again returns the new saved certificate, with a verifying chain
	c3, err := b.requestCert(ak, mac, sp, sk)
	b.must(err)
	if c3.Fingerprint != c2.Fingerprint || c3.OwnerCertStatus != OwnerCertSaved {
		t.Fatalf("saved %+v", c3)
	}
	if _, err := rarxai.VerifyChain(c3.Chain, pol); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range b.ownerLog()["cert.owner_issue"] {
		found = found || strings.Contains(e.Detail, "status="+OwnerCertReissuedCA)
	}
	if !found {
		t.Fatal("reissue not owner-audited")
	}
}

// QA L-b (f70e34f): certificates revoked in the owner panel (revocation list) do not count against the
// per-device cap.
func TestCertCapIgnoresRevoked(t *testing.T) {
	b := newDevHubEnv(t)
	mac, _ := b.pair(b.lead, b.sess, rarxai.DeviceMac)
	var fps []string
	for i := 0; i < maxCertsPerDevice; i++ {
		c, _, err := b.devCert(b.auth, mac)
		b.must(err)
		fps = append(fps, c.Fingerprint)
	}
	_, _, err := b.devCert(b.auth, mac)
	wantCode(t, err, 409, "too_many_certs")
	b.svc.mu.Lock()
	id, err := b.svc.nextID(b.ctx, fMod, "Revocation")
	b.must(err)
	b.must(b.svc.put(b.ctx, fMod, "Revocation", id, &Revocation{ID: id, Kind: RevokeCert, Value: fps[0], Reason: "panel", CreatedMs: b.svc.nowMs()}, nil))
	b.svc.dropRevCache()
	b.svc.mu.Unlock()
	_, _, err = b.devCert(b.auth, mac)
	b.must(err)
}

// Issuance needs the issuing CA: before issuing.bundle.json is loaded, the owner gets 501 like everyone.
// With an issuing CA in the chain, the owner certificate is good for as long as that CA certificate is.
func TestOwnerCertNeedsIssuingCA(t *testing.T) {
	b := newDevHubEnv(t)
	owner, sess, keys, _ := provisionedOwner(t, b)
	ak, err := b.svc.AuthenticateKey(b.ctx, keys.BuildKey, "5.5.5.9")
	b.must(err)
	mac, _ := b.pair(owner, sess, rarxai.DeviceMac)
	b.svc.cfg.CertIssuer = nil
	sp, sk, _ := rarxai.NewKeyPair()
	_, err = b.requestCert(ak, mac, sp, sk)
	wantCode(t, err, 501, "cert_issuer_not_configured")
	if acct, _ := b.svc.Account(b.ctx, owner.ID); len(acct.OwnerCerts) != 0 {
		t.Fatal("nothing saved without an issuer")
	}
	ip, ik, _ := rarxai.NewKeyPair()
	now := b.clk.Now()
	ca := &rarxai.Cert{Serial: "issuing", Kind: rarxai.KindCA, Subject: rarxai.Subject{Name: "ra-core issuing CA"}, PublicKey: ip,
		NotBefore: now.Add(-time.Hour).Unix(), NotAfter: now.AddDate(5, 0, 0).Unix(), Test: true}
	b.must(ca.Sign(b.rootPriv))
	b.svc.cfg.CertIssuer, b.svc.cfg.CertIssuerChain = ik, []rarxai.Cert{*ca}
	c, err := b.requestCert(ak, mac, sp, sk)
	b.must(err)
	if len(c.Chain) != 2 || c.Certificate.NotAfter != OwnerCertNotAfter {
		t.Fatalf("%+v", c)
	}
	if _, err := rarxai.VerifyChain(c.Chain, rarxai.ChainPolicy{Roots: b.svc.cfg.Roots, Now: now.AddDate(4, 0, 0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := rarxai.VerifyChain(c.Chain, rarxai.ChainPolicy{Roots: b.svc.cfg.Roots, Now: now.AddDate(6, 0, 0)}); err == nil || !strings.Contains(err.Error(), "certificate 1") {
		t.Fatalf("the issuing CA's own notAfter still bounds the chain: %v", err)
	}
}

// The owner keys never expire, are linked to the owner account, and only their argon2id hashes are stored.
func TestOwnerKeysHashOnly(t *testing.T) {
	b := newDevHubEnv(t)
	owner, _, keys, team := provisionedOwner(t, b)
	acc, err := b.svc.AuthenticateAccountsKey(b.ctx, keys.AccountsKey, "5.5.5.9")
	b.must(err)
	if acc.Key.Kind != KeyKindAccounts || acc.Key.ExpiresMs != 0 || acc.Key.Origin != KeyOriginOwnerProvision || acc.Account.ID != owner.ID || acc.Team.ID != team.ID {
		t.Fatalf("accounts key %+v", acc.Key)
	}
	if _, err := b.svc.AuthenticateKey(b.ctx, keys.AccountsKey, "5.5.5.9"); err == nil {
		t.Fatal("the Accounts key is not an API key")
	}
	b.clk.Advance(100 * 365 * 24 * time.Hour)
	if _, err := b.svc.AuthenticateAccountsKey(b.ctx, keys.AccountsKey, "5.5.5.9"); err != nil {
		t.Fatalf("expired: %v", err)
	}
	// no raw key (nor its random part) anywhere in storage; the hash is argon2id
	for k, txt := range b.st.Dump() {
		for _, raw := range []string{keys.AccountsKey, keys.BuildKey, keys.AccountsKey[len(keyPrefix)+5:], keys.BuildKey[len(keyPrefix)+5:]} {
			if strings.Contains(txt, raw) {
				t.Fatalf("raw key stored in %s", k)
			}
		}
	}
	var stored ApiKey
	ok, err := b.svc.get(b.ctx, fStore, "ApiKey", acc.Key.ID, &stored)
	b.must(err)
	if !ok || !strings.HasPrefix(stored.Hash, "argon2id$") || !VerifySecret(keys.AccountsKey, stored.Hash) {
		t.Fatalf("stored %+v", stored)
	}
	st, err := b.svc.OpsAccountStatus(b.ctx, owner.Email)
	b.must(err)
	if len(st.OwnerKeys) != 2 || st.OwnerKeys[0].Expires != "never" || st.OwnerKeys[1].Expires != "never" {
		t.Fatalf("status keys %+v", st.OwnerKeys)
	}
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), keys.AccountsKey) || strings.Contains(string(raw), "argon2") {
		t.Fatal("status leaks a key or hash")
	}
	// a re-run keeps the existing keys (no second key, nothing returned)
	b.clk.Advance(31 * time.Second)
	res, err := b.svc.ProvisionOwner(b.ctx, ProvisionInput{Email: owner.Email, LifetimeMega: true, Operator: testOperator, Password: testPW, TOTPCode: b.code(owner.ID), AccountsKey: true, BuildKey: true})
	b.must(err)
	if res.Keys.AccountsKey != "" || res.Keys.BuildKey != "" || len(res.Keys.Notes) != 2 {
		t.Fatalf("re-run %+v", res.Keys)
	}
	// ProvisionOwnerDeveloper never drops keys silently
	_, _, err = b.svc.ProvisionOwnerDeveloper(b.ctx, ProvisionInput{Email: owner.Email, AccountsKey: true, Operator: testOperator})
	wantCode(t, err, 400, "use_provision_owner")
	lg := b.ownerLog()
	if len(lg["key.owner_create"]) != 2 || len(lg["cert.owner_policy"]) != 1 {
		t.Fatalf("owner audit %v", lg["key.owner_create"])
	}
	for _, a := range lg["key.owner_create"] {
		if strings.Contains(a.Detail, keys.AccountsKey) || strings.Contains(a.Detail, keys.BuildKey) {
			t.Fatal("audit leaks a key")
		}
	}
}

// Keys need a verified authenticator: an owner-create account without one gets none (nothing is written).
func TestOwnerKeysNeedAuthenticator(t *testing.T) {
	e := newEnv(t)
	e.svc.cfg.OwnerAllowlist = []string{"boss@example.com"}
	_, err := e.svc.OwnerCreate(e.ctx, OwnerCreateInput{Rxa: rxaFor("boss@example.com"), Email: "boss@example.com", AttestedBy: "the owner", Operator: testOperator})
	e.must(err)
	_, err = e.svc.ProvisionOwner(e.ctx, ProvisionInput{Email: "boss@example.com", TeamName: "Boss", LifetimeMega: true, Operator: testOperator, AccountsKey: true})
	wantCode(t, err, 409, "owner_2fa_required")
	st, err := e.svc.OpsAccountStatus(e.ctx, "boss@example.com")
	e.must(err)
	if st.Team != nil || st.MegaLifetime || st.OwnerCertLifetime || len(st.OwnerKeys) != 0 {
		t.Fatalf("refused run changed state: %+v", st)
	}
	// without keys the same account is provisioned, policy included
	r, err := e.svc.ProvisionOwner(e.ctx, ProvisionInput{Email: "boss@example.com", TeamName: "Boss", LifetimeMega: true, Operator: testOperator})
	e.must(err)
	if !r.Status.OwnerCertLifetime || r.Keys != nil {
		t.Fatalf("%+v", r)
	}
}
