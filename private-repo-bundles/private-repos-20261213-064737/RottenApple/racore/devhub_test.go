package racore

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"rottenapple"
	"strings"
	"testing"
	"time"

	"rottenapple/devicekey"
	"rottenapple/rarxai"
)

func newDevHubEnv(t *testing.T, mod ...func(*Config)) *buildEnv {
	b := newBuildEnv(t, mod...)
	b.svc.cfg.CertIssuer = b.rootPriv // tests: the pinned test root issues device certificates directly
	// the dev hub works with build keys (QA B5)
	b.fresh(b.sess)
	var err error
	b.secret, _, err = b.svc.CreateKey(b.ctx, b.lead, b.sess, CreateKeyInput{Name: "build", Build: true})
	b.must(err)
	b.auth, err = b.svc.AuthenticateKey(b.ctx, b.secret, "5.5.5.5")
	b.must(err)
	return b
}

// uploadFrom uploads with device k's proof (the device that holds the signing certificate, QA B3).
func (b *buildEnv) uploadFrom(a *KeyAuth, k devicekey.Signer, data []byte) (*CommitResult, error) {
	b.t.Helper()
	n, _, err := b.svc.NewUploadChallenge(b.ctx, a)
	b.must(err)
	fp := devicekey.Fingerprint(k.Kind(), k.PublicKey())
	sig, err := k.Sign(devicekey.UploadMessage(n, a.Team.ID, fp, int64(len(data)), shaHex(data)))
	b.must(err)
	info, err := b.svc.InitDeviceUpload(b.ctx, a, int64(len(data)), shaHex(data), &DeviceProof{Fingerprint: fp, Nonce: n, Signature: base64.StdEncoding.EncodeToString(sig)})
	if err != nil {
		return nil, err
	}
	for i := int64(0); i < info.Chunks; i++ {
		lo, hi := i*info.ChunkSize, (i+1)*info.ChunkSize
		if hi > int64(len(data)) {
			hi = int64(len(data))
		}
		b.must(b.svc.PutChunk(b.ctx, a, info.ID, i, shaHex(data[lo:hi]), strings.NewReader(string(data[lo:hi]))))
	}
	return b.svc.CommitUpload(b.ctx, a, info.ID)
}

// pair runs the whole pairing flow for a fresh software device key on the given platform.
func (b *buildEnv) pair(actor *Account, sess *Session, platform string) (devicekey.Software, *DevDevice) {
	b.t.Helper()
	k, err := devicekey.NewSoftware()
	b.must(err)
	pubHex := hex.EncodeToString(k.PublicKey())
	sig, _ := k.Sign(PairMessage(platform, k.Kind(), pubHex, "Build box"))
	st, err := b.svc.StartPairing(b.ctx, "203.0.113.9", "Build box", platform, k.Kind(), pubHex, base64.StdEncoding.EncodeToString(sig))
	b.must(err)
	b.fresh(sess)
	_, d, err := b.svc.DecidePairing(b.ctx, actor, sess, st.Code, "", true)
	b.must(err)
	return k, d
}

func (b *buildEnv) hubProof(a *KeyAuth, k devicekey.Signer, purpose string, extra ...string) HubProof {
	b.t.Helper()
	n, _, err := b.svc.NewHubChallenge(b.ctx, a, purpose)
	b.must(err)
	fp := devicekey.Fingerprint(k.Kind(), k.PublicKey())
	sig, err := k.Sign(HubDeviceMessage(purpose, n, a.Team.ID, fp, extra...))
	b.must(err)
	return HubProof{Device: fp, Nonce: n, Signature: base64.StdEncoding.EncodeToString(sig)}
}

// devCert asks the store for a certificate for a new signing key held on device k.
func (b *buildEnv) devCert(a *KeyAuth, k devicekey.Signer) (*CertIssued, ed25519.PrivateKey, error) {
	b.t.Helper()
	sp, sk, err := rarxai.NewKeyPair()
	b.must(err)
	pubHex := hex.EncodeToString(sp)
	p := b.hubProof(a, k, HubPurposeCert, pubHex)
	ksig := ed25519.Sign(sk, HubDeviceMessage(HubPurposeCert, p.Nonce, a.Team.ID, p.Device, pubHex))
	c, err := b.svc.RequestDeviceCert(b.ctx, a, CertRequestIn{HubProof: p, PublicKey: pubHex, KeySignature: base64.StdEncoding.EncodeToString(ksig)})
	return c, sk, err
}

// pkgSigned packs a macOS app signed with the given chain and key, declaring svcs and listing sdks.
func (b *buildEnv) pkgSigned(appID string, build int, svcs, sdks []string, chain []rarxai.Cert, key ed25519.PrivateKey) []byte {
	b.t.Helper()
	dir := b.t.TempDir()
	for rel, c := range map[string]string{"Payload/App.app/Contents/Info.plist": "<plist/>", "Payload/App.app/Contents/MacOS/App": "exe"} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		b.must(os.MkdirAll(filepath.Dir(p), 0o755))
		b.must(os.WriteFile(p, []byte(c), 0o644))
	}
	m := rarxai.Manifest{Format: 1, AppID: appID, Name: "App", Version: "1.0.0", Build: build, Channel: "production", Team: b.team.CertTeamID,
		Platforms: []rarxai.Platform{{OS: "macos", Arch: []string{"arm64"}, MinOS: "13.0"}},
		Entry:     rarxai.EntryPoint{Type: "app-bundle", Path: "Payload/App.app", BundleID: appID},
		Runtime:   rarxai.Runtime{Kind: "native", Languages: []string{"swift"}, Bundled: true},
		Hardware:  rarxai.Hardware{MinRAMMB: 4096, MinDiskMB: 100, GPU: "metal", Source: "declared"},
		Age:       rarxai.Age{Rating: "everyone"},
		Launcher:  rarxai.Launcher{Splash: rarxai.Splash{Mode: "default"}, Style: rarxai.Style{Default: "poison", UserPick: true}},
		Update:    rarxai.Update{Sources: []rarxai.UpdateSource{{Kind: "redx"}}, MinLauncher: rottenapple.Version()},
		SDKs:      sdks,
	}
	for _, s := range svcs {
		m.Services = append(m.Services, rarxai.Service{ID: s, V: 1, Reason: "test"})
	}
	out := filepath.Join(b.t.TempDir(), "app.rarxai")
	_, err := rarxai.Pack(rarxai.PackOptions{SrcDir: dir, Manifest: m, Key: key, Chain: chain, Out: out, Tool: "test/0", Now: b.clk.Now()})
	b.must(err)
	data, err := os.ReadFile(out)
	b.must(err)
	return data
}

// rootSigned is pkgSigned with a fresh certificate from the test root (no device binding).
func (b *buildEnv) rootSigned(appID string, build int, svcs, sdks []string) []byte {
	dp, dk, err := rarxai.NewKeyPair()
	b.must(err)
	now := b.clk.Now()
	cert, err := rarxai.IssueDeveloperCert(b.rootPriv, dp, rarxai.Subject{Name: "Dev", TeamID: b.team.CertTeamID, DevID: "dv"}, "1", now.Add(-time.Hour), now.Add(30*24*time.Hour), true)
	b.must(err)
	return b.pkgSigned(appID, build, svcs, sdks, []rarxai.Cert{*cert}, dk)
}

func (b *buildEnv) uploadWith(a *KeyAuth, data []byte) (*CommitResult, error) {
	b.t.Helper()
	info, err := b.svc.InitUpload(b.ctx, a, int64(len(data)), shaHex(data))
	b.must(err)
	for n := int64(0); n < info.Chunks; n++ {
		lo, hi := n*info.ChunkSize, (n+1)*info.ChunkSize
		if hi > int64(len(data)) {
			hi = int64(len(data))
		}
		b.must(b.svc.PutChunk(b.ctx, a, info.ID, n, shaHex(data[lo:hi]), strings.NewReader(string(data[lo:hi]))))
	}
	return b.svc.CommitUpload(b.ctx, a, info.ID)
}

func (b *buildEnv) setLevel(level int) {
	b.t.Helper()
	b.svc.mu.Lock()
	defer b.svc.mu.Unlock()
	t, err := b.svc.Team(b.ctx, b.team.ID)
	b.must(err)
	t.Level = level
	b.must(b.svc.put(b.ctx, fStore, "Team", t.ID, t, nil))
	b.team = t
}

func (b *buildEnv) keyFor(actor *Account, sess *Session, in CreateKeyInput) *KeyAuth {
	b.t.Helper()
	b.fresh(sess)
	secret, _, err := b.svc.CreateKey(b.ctx, actor, sess, in)
	b.must(err)
	a, err := b.svc.AuthenticateKey(b.ctx, secret, "5.5.5.5")
	b.must(err)
	return a
}

func TestDevicePairingFlow(t *testing.T) {
	b := newDevHubEnv(t)
	k, _ := devicekey.NewSoftware()
	pubHex := hex.EncodeToString(k.PublicKey())
	good, _ := k.Sign(PairMessage(rarxai.DeviceWindows, k.Kind(), pubHex, "Gaming PC"))
	enc := base64.StdEncoding.EncodeToString

	_, err := b.svc.StartPairing(b.ctx, "1.2.3.4", "Gaming PC", "linux", k.Kind(), pubHex, enc(good))
	wantCode(t, err, 400, "bad_platform")
	_, err = b.svc.StartPairing(b.ctx, "1.2.3.4", "Other name", rarxai.DeviceWindows, k.Kind(), pubHex, enc(good))
	wantCode(t, err, 400, "bad_signature") // the signature covers the name and the platform
	st, err := b.svc.StartPairing(b.ctx, "1.2.3.4", "Gaming PC", rarxai.DeviceWindows, k.Kind(), pubHex, enc(good))
	b.must(err)
	if len(st.Code) != 9 || st.Code[4] != '-' || st.PollSecret == "" || !strings.Contains(st.ApproveURL, "pair="+st.Code) {
		t.Fatalf("start %+v", st)
	}

	// the device polls: pending, and a wrong secret looks like no pairing at all
	v, err := b.svc.PairingStatus(b.ctx, st.Code, st.PollSecret)
	b.must(err)
	if v.State != "pending" {
		t.Fatalf("state %s", v.State)
	}
	_, err = b.svc.PairingStatus(b.ctx, st.Code, "wrong")
	wantCode(t, err, 404, "not_found")

	// the dashboard shows what is being approved (codes are case and dash insensitive)
	v, err = b.svc.LookupPairing(b.ctx, b.lead, strings.ToLower(strings.ReplaceAll(st.Code, "-", "")))
	b.must(err)
	if v.Platform != rarxai.DeviceWindows || strings.Join(v.Targets, ",") != "android,linux,web,windows" || v.Name != "Gaming PC" {
		t.Fatalf("view %+v", v)
	}
	// approval needs a fresh 2FA step-up
	b.clk.Advance(6 * time.Minute)
	_, _, err = b.svc.DecidePairing(b.ctx, b.lead, b.sess, st.Code, "", true)
	wantCode(t, err, 403, "step_up_required")
	b.fresh(b.sess)
	_, d, err := b.svc.DecidePairing(b.ctx, b.lead, b.sess, st.Code, "Josh's PC", true)
	b.must(err)
	if d.Platform != rarxai.DeviceWindows || d.Name != "Josh's PC" || d.Team != b.team.ID {
		t.Fatalf("device %+v", d)
	}
	_, _, err = b.svc.DecidePairing(b.ctx, b.lead, b.sess, st.Code, "", true)
	wantCode(t, err, 409, "pairing_closed")
	v, err = b.svc.PairingStatus(b.ctx, st.Code, st.PollSecret)
	b.must(err)
	if v.State != "approved" || v.Device != d.ID || v.Team != b.team.ID {
		t.Fatalf("after approval %+v", v)
	}
	devs, err := b.svc.Devices(b.ctx, b.lead)
	b.must(err)
	if len(devs) != 1 || devs[0].Platform != rarxai.DeviceWindows {
		t.Fatalf("devices %+v", devs)
	}

	// pairings expire after 10 minutes
	sig2, _ := func() ([]byte, string) {
		k2, _ := devicekey.NewSoftware()
		pubHex = hex.EncodeToString(k2.PublicKey())
		s, _ := k2.Sign(PairMessage(rarxai.DeviceMac, k2.Kind(), pubHex, "Mac"))
		return s, ""
	}()
	st2, err := b.svc.StartPairing(b.ctx, "1.2.3.4", "Mac", rarxai.DeviceMac, devicekey.KindSoftware, pubHex, enc(sig2))
	b.must(err)
	b.clk.Advance(11 * time.Minute)
	b.fresh(b.sess)
	_, _, err = b.svc.DecidePairing(b.ctx, b.lead, b.sess, st2.Code, "", true)
	wantCode(t, err, 404, "not_found")

	// guessing codes is throttled per account
	for i := 0; i < 12; i++ {
		_, err = b.svc.LookupPairing(b.ctx, b.lead, "AAAA-AAAA")
	}
	wantCode(t, err, 429, "too_many_attempts")
}

func TestDeviceCertsCarryThePlatform(t *testing.T) {
	b := newDevHubEnv(t)
	win, winDev := b.pair(b.lead, b.sess, rarxai.DeviceWindows)
	mac, macDev := b.pair(b.lead, b.sess, rarxai.DeviceMac)

	// no issuer configured: 501
	b.svc.cfg.CertIssuer = nil
	_, _, err := b.devCert(b.auth, mac)
	wantCode(t, err, 501, "cert_issuer_not_configured")
	b.svc.cfg.CertIssuer = b.rootPriv

	wc, wk, err := b.devCert(b.auth, win)
	b.must(err)
	if strings.Join(wc.Platforms, ",") != "android,linux,web,windows" || wc.Certificate.Device != winDev.Fingerprint || !wc.Certificate.Test {
		t.Fatalf("windows cert %+v", wc.Certificate)
	}
	mc, mk, err := b.devCert(b.auth, mac)
	b.must(err)
	if strings.Join(mc.Platforms, ",") != "ios,linux,macos,web" || mc.Certificate.Subject.TeamID != b.team.CertTeamID ||
		!rxtTeamRe.MatchString(mc.Certificate.Subject.TeamID) || mc.Certificate.Subject.DevID != rxaFor(b.lead.Email).ID || mc.Certificate.Subject.Name != "Acme" {
		t.Fatalf("mac cert %+v", mc.Certificate)
	}

	// a key that is not held by the device: the signing key's own signature is required
	sp, _, _ := rarxai.NewKeyPair()
	_, otherKey, _ := rarxai.NewKeyPair()
	p := b.hubProof(b.auth, mac, HubPurposeCert, hex.EncodeToString(sp))
	bad := ed25519.Sign(otherKey, HubDeviceMessage(HubPurposeCert, p.Nonce, b.team.ID, p.Device, hex.EncodeToString(sp)))
	_, err = b.svc.RequestDeviceCert(b.ctx, b.auth, CertRequestIn{HubProof: p, PublicKey: hex.EncodeToString(sp), KeySignature: base64.StdEncoding.EncodeToString(bad)})
	wantCode(t, err, 400, "bad_key_signature")
	// a replayed challenge
	_, err = b.svc.RequestDeviceCert(b.ctx, b.auth, CertRequestIn{HubProof: p, PublicKey: hex.EncodeToString(sp), KeySignature: base64.StdEncoding.EncodeToString(bad)})
	wantCode(t, err, 403, "bad_challenge")
	// an unregistered device
	stranger, _ := devicekey.NewSoftware()
	_, _, err = b.devCert(b.auth, stranger)
	wantCode(t, err, 403, "bad_device_signature")
	// no device proof at all
	_, err = b.svc.RequestDeviceCert(b.ctx, b.auth, CertRequestIn{PublicKey: hex.EncodeToString(sp), KeySignature: "AA=="})
	wantCode(t, err, 403, "device_required")
	// an upload challenge cannot be used for a certificate, nor a certificate challenge for an upload
	un, _, _ := b.svc.NewUploadChallenge(b.ctx, b.auth)
	sig, _ := mac.Sign(HubDeviceMessage(HubPurposeCert, un, b.team.ID, macDev.Fingerprint, hex.EncodeToString(sp)))
	_, err = b.svc.RequestDeviceCert(b.ctx, b.auth, CertRequestIn{HubProof: HubProof{Device: macDev.Fingerprint, Nonce: un, Signature: base64.StdEncoding.EncodeToString(sig)}, PublicKey: hex.EncodeToString(sp), KeySignature: "AA=="})
	wantCode(t, err, 403, "bad_challenge")

	// a Mac app signed with the Windows device's certificate is refused; with the Mac's it is accepted
	_, err = b.uploadFrom(b.auth, win, b.pkgSigned("com.acme.plat", 1, nil, nil, wc.Chain, wk))
	ae := wantCode(t, err, 422, "wrong_platform")
	if !strings.Contains(ae.Message, "Mac registered to your dev account") {
		t.Fatalf("message %q", ae.Message)
	}
	res, err := b.uploadFrom(b.auth, mac, b.pkgSigned("com.acme.plat", 1, nil, nil, mc.Chain, mk))
	b.must(err)
	if res.Build.CertFingerprint != mc.Fingerprint {
		t.Fatal("build records the device certificate")
	}

	// revoking the Mac revokes its certificates through the revocation list
	b.fresh(b.sess)
	b.must(b.svc.RevokeDevice(b.ctx, b.lead, b.sess, macDev.ID))
	if !b.svc.revoked(mc.Fingerprint) || b.svc.revoked(wc.Fingerprint) {
		t.Fatal("only the removed device's certificates are revoked")
	}
	certs, err := b.svc.TeamCerts(b.ctx, b.lead)
	b.must(err)
	for _, c := range certs {
		if (c.Device == macDev.ID) != (c.RevokedMs != 0) {
			t.Fatalf("cert %+v", c)
		}
	}
	_, err = b.uploadWith(b.auth, b.pkgSigned("com.acme.plat", 2, nil, nil, mc.Chain, mk))
	wantCode(t, err, 422, "bad_certificate")
	// revoking twice adds nothing
	revs, _ := b.svc.listRevocations(b.ctx)
	b.must(b.svc.RevokeDevice(b.ctx, b.lead, b.sess, macDev.ID))
	if again, _ := b.svc.listRevocations(b.ctx); len(again) != len(revs) {
		t.Fatal("revocation is idempotent")
	}

	// a certificate that is not device-bound is refused once the store requires device certificates
	b.svc.cfg.RequireDeviceCerts = true
	_, err = b.uploadWith(b.auth, b.rootSigned("com.acme.plat", 3, nil, nil))
	wantCode(t, err, 422, "device_cert_required")
}

func TestBuildKeysScopesAndCheck(t *testing.T) {
	b := newDevHubEnv(t)
	_, err := b.svc.CreateCatalogApp(b.ctx, b.lead, "com.acme.one", "One")
	b.must(err)
	_, err = b.svc.CreateCatalogApp(b.ctx, b.lead, "com.acme.two", "Two")
	b.must(err)
	b.fresh(b.sess)
	_, _, err = b.svc.CreateKey(b.ctx, b.lead, b.sess, CreateKeyInput{Name: "x", Build: true, Scope: "everyone"})
	wantCode(t, err, 400, "bad_scope")
	_, _, err = b.svc.CreateKey(b.ctx, b.lead, b.sess, CreateKeyInput{Name: "x", Build: true, Apps: []string{"com.other.app"}})
	wantCode(t, err, 400, "unknown_app")

	one := b.keyFor(b.lead, b.sess, CreateKeyInput{Name: "one only", Build: true, Scope: KeyScopeIndividual, Apps: []string{"com.acme.one"}})
	if one.Key.Kind != KeyKindBuild || one.Key.Scope != KeyScopeIndividual || strings.Join(one.Key.Apps, ",") != "com.acme.one" {
		t.Fatalf("key %+v", one.Key)
	}
	// app scope at upload
	_, err = b.uploadWith(one, b.rootSigned("com.acme.two", 1, nil, nil))
	wantCode(t, err, 403, "key_app_not_allowed")
	_, err = b.uploadWith(one, b.rootSigned("com.acme.one", 1, nil, nil))
	b.must(err)

	// the key check needs a registered device's signature
	mac, macDev := b.pair(b.lead, b.sess, rarxai.DeviceMac)
	_, err = b.svc.CheckKey(b.ctx, one, &HubProof{})
	wantCode(t, err, 403, "device_required")
	p := b.hubProof(one, mac, HubPurposeKeyCheck)
	kc, err := b.svc.CheckKey(b.ctx, one, &p)
	b.must(err)
	if !kc.OK || kc.Device.ID != macDev.ID || strings.Join(kc.Targets, ",") != "ios,linux,macos,web" || kc.Context.Role != HubOwner || strings.Join(kc.Context.Apps, ",") != "com.acme.one" {
		t.Fatalf("check %+v", kc)
	}
	if kc.Context.Review.PaidCents != 1000 || kc.Context.Review.ExpeditedCents != 5000 || kc.Context.Review.ExpeditedHours != 6 || kc.Context.Review.MegaFreeExpedites != 1 || kc.Context.Review.MinAge != 13 {
		t.Fatalf("review rules %+v", kc.Context.Review)
	}
	if got, _ := b.svc.Devices(b.ctx, b.lead); got[0].LastUsedMs == 0 {
		t.Fatal("last seen is updated")
	}

	// an individual key does not work with a teammate's device; a team key does
	mate, mateSess := b.dev("mate@example.com")
	b.verifyEmail(mate)
	b.fresh(b.sess)
	inv, err := b.svc.InviteToTeam(b.ctx, b.lead, b.sess, "mate@example.com", HubDeveloper)
	b.must(err)
	_, err = b.svc.AcceptInvite(b.ctx, mate, inv.ID)
	b.must(err)
	mk, _ := b.pair(mate, mateSess, rarxai.DeviceWindows)
	p = b.hubProof(one, mk, HubPurposeKeyCheck)
	_, err = b.svc.CheckKey(b.ctx, one, &p)
	wantCode(t, err, 403, "device_not_yours")
	team := b.keyFor(b.lead, b.sess, CreateKeyInput{Name: "team", Build: true})
	p = b.hubProof(team, mk, HubPurposeKeyCheck)
	_, err = b.svc.CheckKey(b.ctx, team, &p)
	b.must(err)

	// every create, use and revoke is audited and visible to the team owner
	b.must(b.svc.RevokeKey(b.ctx, b.lead, one.Key.ID))
	l, err := b.svc.HubAudit(b.ctx, b.lead)
	b.must(err)
	kinds := map[string]int{}
	for _, e := range l {
		kinds[e.Kind]++
	}
	for _, k := range []string{"key.create", "key.use", "key.revoke", "device.pair", "team.invite", "team.invite.accept"} {
		if kinds[k] == 0 {
			t.Errorf("no %s in the hub audit (%v)", k, kinds)
		}
	}
	_, err = b.svc.HubAudit(b.ctx, mate)
	wantCode(t, err, 403, "forbidden")
	// the key no longer authenticates
	h, err := b.svc.DevHub(b.ctx, b.lead)
	b.must(err)
	revoked := 0
	for _, k := range h.Keys {
		if k.Status == "revoked" {
			revoked++
		}
	}
	if revoked != 1 || h.Role != HubOwner || len(h.Devices) != 2 {
		t.Fatalf("hub %+v", h)
	}
}

func TestTeamsInvitesAndSetup(t *testing.T) {
	b := newDevHubEnv(t)
	// setup: individual or team
	solo, soloSess := b.dev("solo@example.com")
	_, err := b.svc.SetupDevAccount(b.ctx, solo, "crowd", "x", 0)
	wantCode(t, err, 400, "bad_kind")
	st, err := b.svc.SetupDevAccount(b.ctx, solo, "individual", "Solo", 7)
	b.must(err)
	if st.Kind != "individual" || st.SeatsMax != 1 {
		t.Fatalf("solo %+v", st)
	}
	b.fresh(soloSess)
	_, err = b.svc.InviteToTeam(b.ctx, solo, soloSess, "x@example.com", HubViewer)
	wantCode(t, err, 409, "individual_account")
	plain := b.user("plain@example.com")
	_, err = b.svc.SetupDevAccount(b.ctx, plain, "team", "Nope", 3)
	wantCode(t, err, 403, "dev_verification_required")

	// invites on the team account (3 seats: the owner and two more)
	b.fresh(b.sess)
	_, err = b.svc.InviteToTeam(b.ctx, b.lead, b.sess, "not an email", HubDeveloper)
	wantCode(t, err, 400, "bad_email")
	_, err = b.svc.InviteToTeam(b.ctx, b.lead, b.sess, "a@example.com", HubOwner)
	wantCode(t, err, 400, "bad_role")
	devInv, err := b.svc.InviteToTeam(b.ctx, b.lead, b.sess, "plain@example.com", HubDeveloper)
	b.must(err)
	_, err = b.svc.InviteToTeam(b.ctx, b.lead, b.sess, "Plain@Example.com", HubViewer)
	wantCode(t, err, 409, "invite_exists")
	viewInv, err := b.svc.InviteToTeam(b.ctx, b.lead, b.sess, "viewer@example.com", HubViewer)
	b.must(err)
	_, err = b.svc.InviteToTeam(b.ctx, b.lead, b.sess, "third@example.com", HubViewer)
	wantCode(t, err, 409, "no_free_seat")

	// accepting: own verified email only; developer seats need an ID-verified developer
	_, err = b.svc.AcceptInvite(b.ctx, solo, devInv.ID)
	wantCode(t, err, 404, "not_found")
	_, err = b.svc.AcceptInvite(b.ctx, plain, devInv.ID)
	wantCode(t, err, 403, "email_not_verified")
	b.verifyEmail(plain)
	mine, err := b.svc.MyInvites(b.ctx, plain)
	b.must(err)
	if len(mine) != 1 || mine[0].TeamName != "Acme" {
		t.Fatalf("my invites %+v", mine)
	}
	_, err = b.svc.AcceptInvite(b.ctx, plain, devInv.ID)
	wantCode(t, err, 403, "dev_verification_required")
	b.must(b.svc.RevokeInvite(b.ctx, b.lead, devInv.ID))
	_, err = b.svc.AcceptInvite(b.ctx, plain, devInv.ID)
	wantCode(t, err, 409, "invite_closed")

	viewer := b.user("viewer@example.com")
	b.verifyEmail(viewer)
	tm, err := b.svc.AcceptInvite(b.ctx, viewer, viewInv.ID)
	b.must(err)
	if hubRole(tm, viewer.ID) != HubViewer || hubRole(tm, b.lead.ID) != HubOwner {
		t.Fatal("roles")
	}
	// a viewer cannot invite, register devices or see the audit
	vs, _ := b.login("viewer@example.com")
	b.enroll(vs)
	b.fresh(vs)
	_, err = b.svc.InviteToTeam(b.ctx, viewer, vs, "z@example.com", HubViewer)
	wantCode(t, err, 403, "forbidden")

	// invites expire after 14 days
	inv, err := b.svc.InviteToTeam(b.ctx, b.lead, func() *Session { b.fresh(b.sess); return b.sess }(), "late@example.com", HubViewer)
	b.must(err)
	late := b.user("late@example.com")
	b.verifyEmail(late)
	b.clk.Advance(15 * 24 * time.Hour)
	_, err = b.svc.AcceptInvite(b.ctx, late, inv.ID)
	wantCode(t, err, 409, "invite_closed")
}

func TestAppSDKSelection(t *testing.T) {
	b := newDevHubEnv(t)
	app, err := b.svc.CreateCatalogApp(b.ctx, b.lead, "com.acme.sdk", "SDK app")
	b.must(err)
	// level 0: nothing is unlocked yet
	_, err = b.svc.SetAppSDKs(b.ctx, b.lead, app.ID, []string{"redx"})
	wantCode(t, err, 403, "sdk_locked")
	b.setLevel(1)
	_, err = b.svc.SetAppSDKs(b.ctx, b.lead, app.ID, []string{"warp"})
	wantCode(t, err, 400, "unknown_sdk")
	_, err = b.svc.SetAppSDKs(b.ctx, b.lead, app.ID, []string{"redx", "gendragoon"})
	ae := wantCode(t, err, 403, "sdk_locked")
	if !strings.Contains(ae.Message, "gendragoon (level 2)") {
		t.Fatalf("message %q", ae.Message)
	}
	v, err := b.svc.SetAppSDKs(b.ctx, b.lead, app.ID, []string{"redx", "crash", "quicklaunch", "redx"})
	b.must(err)
	if strings.Join(v.Selected, ",") != "crash,quicklaunch,redx" || strings.Join(v.Services, ",") != "crash,data.redx,redx" {
		t.Fatalf("view %+v", v)
	}
	got, err := b.svc.GetAppSDKs(b.ctx, b.lead, app.ID)
	b.must(err)
	unl := map[string]bool{}
	for _, s := range got.SDKs {
		unl[s.ID] = s.Unlocked
	}
	if !unl["redx"] || unl["gendragoon"] || unl["corepay"] || unl["realmoney"] {
		t.Fatalf("unlocks %v", unl)
	}
	kv, err := b.svc.KeyAppSDKs(b.ctx, b.auth, "com.acme.sdk")
	b.must(err)
	if strings.Join(kv.Selected, ",") != "crash,quicklaunch,redx" {
		t.Fatalf("key view %+v", kv)
	}
	_, err = b.svc.KeyAppSDKs(b.ctx, b.auth, "com.other.app")
	wantCode(t, err, 404, "not_found")

	// upload: the manifest lists the SDKs, only selected and unlocked ones
	_, err = b.uploadWith(b.auth, b.rootSigned("com.acme.sdk", 1, []string{"redx"}, nil))
	wantCode(t, err, 422, "sdk_manifest_missing")
	_, err = b.uploadWith(b.auth, b.rootSigned("com.acme.sdk", 1, []string{"redx"}, []string{"redx", "storage"}))
	wantCode(t, err, 422, "sdk_locked")
	_, err = b.uploadWith(b.auth, b.rootSigned("com.acme.sdk", 1, []string{"redx"}, []string{"redx", "datalink"}))
	wantCode(t, err, 422, "sdk_not_selected")
	res, err := b.uploadWith(b.auth, b.rootSigned("com.acme.sdk", 1, []string{"redx", "crash"}, []string{"redx", "crash"}))
	b.must(err)
	if strings.Join(res.Build.Allowed, ",") != "crash,redx" {
		t.Fatalf("allowed %v", res.Build.Allowed)
	}

	// an app without a selection: legacy uploads pass unless the store requires a selection
	_, err = b.uploadWith(b.auth, b.rootSigned("com.acme.free", 1, []string{"crash"}, nil))
	b.must(err)
	b.svc.cfg.RequireSDKSelection = true
	_, err = b.uploadWith(b.auth, b.rootSigned("com.acme.free", 2, []string{"crash"}, nil))
	wantCode(t, err, 422, "sdk_selection_required")

	// owners and admins are exempt from the SDK rules
	b.grant(b.lead, RoleAdmin)
	admin, err := b.svc.AuthenticateKey(b.ctx, b.secret, "5.5.5.5")
	b.must(err)
	_, err = b.uploadWith(admin, b.rootSigned("com.acme.sdk", 2, []string{"redx", "gendragoon"}, []string{"redx", "gendragoon"}))
	b.must(err)
	lead, _ := b.svc.Account(b.ctx, b.lead.ID)
	_, err = b.svc.SetAppSDKs(b.ctx, lead, app.ID, []string{"realmoney"})
	b.must(err)
}

func TestDevHubHTTP(t *testing.T) {
	b := newDevHubEnv(t)
	srv := httptest.NewServer(b.svc.Handler())
	defer srv.Close()
	do := func(method, path, tok, body string) (int, map[string]interface{}) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		b.must(err)
		defer res.Body.Close()
		var out map[string]interface{}
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	// without a key, RottenCore / QuickLaunch are told to create one in the store
	code, out := do("POST", "/v1/devhub/challenge", "", `{"purpose":"cert"}`)
	if code != 401 || out["error"] != "build_key_required" || !strings.Contains(out["message"].(string), "Developer > API keys") {
		t.Fatalf("%d %v", code, out)
	}
	code, out = do("GET", "/v1/devhub/context", b.secret, "")
	if code != 200 || out["teamName"] != "Acme" || out["role"] != "owner" {
		t.Fatalf("context %d %v", code, out)
	}
	code, out = do("POST", "/v1/devhub/challenge", b.secret, `{"purpose":"keycheck"}`)
	if code != 201 || out["nonce"] == "" {
		t.Fatalf("challenge %d %v", code, out)
	}
	// pairing through HTTP
	k, _ := devicekey.NewSoftware()
	pubHex := hex.EncodeToString(k.PublicKey())
	sig, _ := k.Sign(PairMessage("macos", k.Kind(), pubHex, "Mac mini"))
	body, _ := json.Marshal(map[string]string{"name": "Mac mini", "platform": "macos", "kind": k.Kind(), "publicKey": pubHex, "signature": base64.StdEncoding.EncodeToString(sig)})
	code, out = do("POST", "/v1/devhub/pairings", "", string(body))
	if code != 201 || out["code"] == nil {
		t.Fatalf("pair %d %v", code, out)
	}
	code, _ = do("GET", "/v1/dev/hub", "", "")
	if code != 401 {
		t.Fatalf("the hub needs a session: %d", code)
	}
	code, out = do("GET", "/v1/devhub/ca/chain", "", "")
	if code != 200 || out["issuing"] != true {
		t.Fatalf("chain %d %v", code, out)
	}
}
