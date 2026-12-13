package racore

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"

	"rottenapple/rarxai"
)

func TestApprovedReceiptByRoot(t *testing.T) {
	_, priv, err := rarxai.NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	c := newCatEnv(t, func(cfg *Config) { cfg.StoreKey = priv })
	v := c.scanned(1)
	b, err2 := c.svc.getBuild(c.ctx, v.Build)
	c.must(err2)
	_, err = c.svc.ApprovedReceipt(c.ctx, "com.acme.drift", b.PayloadRoot)
	wantCode(t, err, 404, "not_found") // not live yet
	_, err = c.decide(v, "approve", "other")
	c.must(err)
	rc, err := c.svc.ApprovedReceipt(c.ctx, "com.acme.drift", b.PayloadRoot)
	c.must(err)
	_, err = c.svc.ApprovedReceipt(c.ctx, "com.acme.drift", "sha256:"+strings.Repeat("0", 64))
	wantCode(t, err, 404, "not_approved")
	_, err = c.svc.ApprovedReceipt(c.ctx, "com.acme.drift", "nope")
	wantCode(t, err, 400, "bad_root")
	doc, err := base64.StdEncoding.DecodeString(rc.Doc)
	c.must(err)
	if !strings.Contains(string(doc), b.PayloadRoot) || rc.Key != rarxai.KeyFingerprint(c.svc.cfg.StoreKey.Public().(ed25519.PublicKey)) {
		t.Fatalf("%s %+v", doc, rc)
	}
}
