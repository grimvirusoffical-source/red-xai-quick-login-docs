package racore

import (
	"encoding/base64"
	"encoding/hex"
	"testing"
	"time"

	"rottenapple/devicekey"
)

func newDeviceEnv(t *testing.T) *buildEnv {
	return newBuildEnv(t, func(c *Config) { c.AllowUploadWithoutDevice = false })
}

func (b *buildEnv) register(k devicekey.Signer) *DevDevice {
	b.t.Helper()
	b.fresh(b.sess)
	d, err := b.svc.RegisterDevice(b.ctx, b.lead, b.sess, "My Mac", k.Kind(), hex.EncodeToString(k.PublicKey()))
	b.must(err)
	return d
}

func (b *buildEnv) proofFor(k devicekey.Signer, data []byte) *DeviceProof {
	b.t.Helper()
	n, _, err := b.svc.NewUploadChallenge(b.ctx, b.auth)
	b.must(err)
	fp := devicekey.Fingerprint(k.Kind(), k.PublicKey())
	sig, err := k.Sign(devicekey.UploadMessage(n, b.team.ID, fp, int64(len(data)), shaHex(data)))
	b.must(err)
	return &DeviceProof{Fingerprint: fp, Nonce: n, Signature: base64.StdEncoding.EncodeToString(sig)}
}

func TestUploadNeedsARegisteredDevice(t *testing.T) {
	b := newDeviceEnv(t)
	data := b.goodPkg("com.acme.dev", 1)
	_, err := b.svc.InitUpload(b.ctx, b.auth, int64(len(data)), shaHex(data))
	wantCode(t, err, 403, "device_required")

	sw, _ := devicekey.NewSoftware()
	// an unregistered key is refused, and the challenge is used up by the attempt
	p := b.proofFor(sw, data)
	_, err = b.svc.InitDeviceUpload(b.ctx, b.auth, int64(len(data)), shaHex(data), p)
	wantCode(t, err, 403, "bad_device_signature")
	b.register(sw)
	_, err = b.svc.InitDeviceUpload(b.ctx, b.auth, int64(len(data)), shaHex(data), p)
	wantCode(t, err, 403, "bad_challenge")

	// registered: works; a replayed challenge does not
	p = b.proofFor(sw, data)
	info, err := b.svc.InitDeviceUpload(b.ctx, b.auth, int64(len(data)), shaHex(data), p)
	b.must(err)
	b.sendChunks(info, data, nil)
	res, err := b.svc.CommitUpload(b.ctx, b.auth, info.ID)
	b.must(err)
	if res.Build == nil {
		t.Fatal("no build")
	}
	_, err = b.svc.InitDeviceUpload(b.ctx, b.auth, int64(len(data)), shaHex(data), p)
	wantCode(t, err, 403, "bad_challenge")

	// the signature binds the file: a proof for other bytes fails
	other := b.goodPkg("com.acme.dev", 2)
	p = b.proofFor(sw, data)
	_, err = b.svc.InitDeviceUpload(b.ctx, b.auth, int64(len(other)), shaHex(other), p)
	wantCode(t, err, 403, "bad_device_signature")

	// an expired challenge
	p = b.proofFor(sw, other)
	b.clk.Advance(6 * time.Minute)
	_, err = b.svc.InitDeviceUpload(b.ctx, b.auth, int64(len(other)), shaHex(other), p)
	wantCode(t, err, 403, "bad_challenge")

	// another team's challenge cannot be used
	otherTeam, err := b.svc.CreateTeam(b.ctx, func() *Account { a, s := b.dev("dev2@example.com"); b.fresh(s); return a }(), "Other", 3)
	b.must(err)
	theirs, _, err := b.svc.NewUploadChallenge(b.ctx, &KeyAuth{Team: otherTeam})
	b.must(err)
	p = b.proofFor(sw, other)
	p.Nonce = theirs
	_, err = b.svc.InitDeviceUpload(b.ctx, b.auth, int64(len(other)), shaHex(other), p)
	wantCode(t, err, 403, "bad_challenge")

	// Secure Enclave kind (P-256): the server verifies it (the macOS signer itself is a stub)
	pk, _ := devicekey.NewP256ForTests()
	b.register(pk)
	p = b.proofFor(pk, other)
	_, err = b.svc.InitDeviceUpload(b.ctx, b.auth, int64(len(other)), shaHex(other), p)
	b.must(err)

	// a removed device can no longer start uploads
	devs, err := b.svc.Devices(b.ctx, b.lead)
	b.must(err)
	if len(devs) != 2 {
		t.Fatalf("%d devices", len(devs))
	}
	b.fresh(b.sess)
	b.must(b.svc.RevokeDevice(b.ctx, b.lead, b.sess, devs[0].ID))
	p = b.proofFor(sw, other)
	_, err = b.svc.InitDeviceUpload(b.ctx, b.auth, int64(len(other)), shaHex(other), p)
	wantCode(t, err, 403, "bad_device_signature")
}

func TestDeviceRegistrationRules(t *testing.T) {
	b := newDeviceEnv(t)
	sw, _ := devicekey.NewSoftware()
	pub := hex.EncodeToString(sw.PublicKey())
	// needs a fresh 2FA step
	b.clk.Advance(time.Hour)
	_, err := b.svc.RegisterDevice(b.ctx, b.lead, b.sess, "Mac", devicekey.KindSoftware, pub)
	wantCode(t, err, 403, "step_up_required")
	b.fresh(b.sess)
	_, err = b.svc.RegisterDevice(b.ctx, b.lead, b.sess, "Mac", "rsa", pub)
	wantCode(t, err, 400, "bad_public_key")
	_, err = b.svc.RegisterDevice(b.ctx, b.lead, b.sess, "Mac", devicekey.KindSecureEnclave, pub)
	wantCode(t, err, 400, "bad_public_key")
	_, err = b.svc.RegisterDevice(b.ctx, b.lead, b.sess, "", devicekey.KindSoftware, pub)
	wantCode(t, err, 400, "bad_name")
	_, err = b.svc.RegisterDevice(b.ctx, b.lead, b.sess, "Mac", devicekey.KindSoftware, pub)
	b.must(err)
	_, err = b.svc.RegisterDevice(b.ctx, b.lead, b.sess, "Mac again", devicekey.KindSoftware, pub)
	wantCode(t, err, 409, "device_exists")
	// a plain user (no team) cannot register
	u := b.user("plain@example.com")
	us, _ := b.login("plain@example.com")
	b.enroll(us)
	b.fresh(us)
	u, _ = b.svc.Account(b.ctx, u.ID)
	_, err = b.svc.RegisterDevice(b.ctx, u, us, "Mac", devicekey.KindSoftware, hex.EncodeToString(func() []byte { k, _ := devicekey.NewSoftware(); return k.PublicKey() }()))
	wantCode(t, err, 409, "no_team")
}

func TestStaffUploadWithoutADevice(t *testing.T) {
	b := newDeviceEnv(t)
	b.grant(b.lead, RoleAdmin)
	auth, err := b.svc.AuthenticateKey(b.ctx, b.secret, "5.5.5.5")
	b.must(err)
	data := b.goodPkg("com.acme.staff", 1)
	if _, err := b.svc.InitUpload(b.ctx, auth, int64(len(data)), shaHex(data)); err != nil {
		t.Fatalf("admin is exempt: %v", err)
	}
}
