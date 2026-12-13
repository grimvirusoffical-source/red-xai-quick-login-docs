package racore

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"rottenapple/rarxai"
)

func TestTesterChannelRules(t *testing.T) {
	c := newRuleEnv(t)
	b := c.commit(1)

	// D21 option, on by default: an unverified address cannot accept
	raw := c.user("new@example.com")
	inv, err := c.svc.InviteTester(c.ctx, c.lead, c.app.ID, "New@Example.com ")
	c.must(err)
	if inv.Email != "new@example.com" || inv.State != TesterInvited {
		t.Fatalf("%+v", inv)
	}
	_, err = c.svc.InviteTester(c.ctx, c.lead, c.app.ID, "new@example.com")
	wantCode(t, err, 409, "already_invited")
	_, err = c.svc.AnswerTesterInvite(c.ctx, raw, inv.ID, true)
	wantCode(t, err, 403, "email_unverified")
	l, err := c.svc.TesterInvitesFor(c.ctx, raw)
	c.must(err)
	if len(l) != 1 {
		t.Fatalf("invites %v", l)
	}
	verified := c.verifyEmail(raw)
	_, err = c.svc.AnswerTesterInvite(c.ctx, verified, inv.ID, true)
	c.must(err)

	// someone else cannot take the invite; the team cannot test its own app
	other := c.verifyEmail(c.user("other@example.com"))
	if _, err := c.svc.AnswerTesterInvite(c.ctx, other, inv.ID, true); err != errNotFound {
		t.Fatalf("someone else's invite: %v", err)
	}
	_, err = c.svc.InviteTester(c.ctx, c.lead, c.app.ID, c.lead.Email)
	wantCode(t, err, 409, "own_team")
	_, _, err = c.svc.StartTestSession(c.ctx, c.verifyEmail(c.lead), b, "lead-device")
	wantCode(t, err, 403, "not_tester")

	// only released builds; only testers
	_, _, err = c.svc.StartTestSession(c.ctx, verified, b, "device-1")
	wantCode(t, err, 409, "not_released")
	c.release(b)
	_, _, err = c.svc.StartTestSession(c.ctx, other, b, "device-2")
	wantCode(t, err, 403, "not_tester")
	c.testFor(verified, b, "device-1", time.Hour)
	if p, _ := c.svc.TestHours(c.ctx, b); p.TestedMs != time.Hour.Milliseconds() {
		t.Fatalf("%+v", p)
	}

	// another team's developer cannot manage this app's testers
	_, sess2 := c.dev("rival@example.com")
	rival, _ := c.svc.Account(c.ctx, sess2.Account)
	c.fresh(sess2)
	_, err = c.svc.CreateTeam(c.ctx, rival, "Rival", 3)
	c.must(err)
	if _, err := c.svc.InviteTester(c.ctx, rival, c.app.ID, "x@example.com"); err != errNotFound {
		t.Fatalf("rival invite: %v", err)
	}

	// removed: past time stays, new sessions are refused
	c.must(c.svc.RemoveTester(c.ctx, c.lead, c.app.ID, inv.ID))
	_, _, err = c.svc.StartTestSession(c.ctx, verified, b, "device-1")
	wantCode(t, err, 403, "not_tester")
	if p, _ := c.svc.TestHours(c.ctx, b); p.TestedMs != time.Hour.Milliseconds() {
		t.Fatalf("after removal %+v", p)
	}

	// decline
	inv2, err := c.svc.InviteTester(c.ctx, c.lead, c.app.ID, "other@example.com")
	c.must(err)
	d, err := c.svc.AnswerTesterInvite(c.ctx, other, inv2.ID, false)
	c.must(err)
	if d.State != TesterDeclined {
		t.Fatal(d.State)
	}

	// cap
	for i := 0; ; i++ {
		_, err := c.svc.InviteTester(c.ctx, c.lead, c.app.ID, fmt.Sprintf("t%d@example.com", i))
		if err != nil {
			wantCode(t, err, 409, "too_many_testers")
			if i != MaxTestersPerApp {
				t.Fatalf("cap at %d", i)
			}
			break
		}
	}
}

func TestUnverifiedTestersOption(t *testing.T) {
	c := newCatEnv(t, func(cfg *Config) { cfg.TestHoursRequired = 15 * time.Hour; cfg.AllowUnverifiedTesters = true })
	a := c.user("loose@example.com")
	inv, err := c.svc.InviteTester(c.ctx, c.lead, c.app.ID, a.Email)
	c.must(err)
	if _, err := c.svc.AnswerTesterInvite(c.ctx, a, inv.ID, true); err != nil {
		t.Fatalf("option off: %v", err)
	}
}

func TestTesterDownloadOverHTTP(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	x := newXAPI(t, func(c *Config) { c.TestHoursRequired = 15 * time.Hour; c.StoreKey = priv })
	b := x.ce.commit(1)
	tester := x.ce.tester("tester@example.com")
	res, err := x.svc.Login(x.ctx, LoginInput{Email: tester.Email, Password: testPW, IP: "198.51.100.9"})
	x.must(err)
	path := fmt.Sprintf("/v1/tester/apps/%d/download", x.ce.app.ID)
	if r := x.raw("GET", path, res.Token, nil, nil); r.Status != 409 {
		t.Fatalf("nothing released: %d %s", r.Status, r.Body)
	}
	r := x.call("GET", "/v1/tester/apps", res.Token, nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	dev := x.session("dev@example.com")
	r = x.call("POST", fmt.Sprintf("/v1/dev/apps/%d/tester-builds", x.ce.app.ID), dev, map[string]interface{}{"buildId": b})
	if r.Status != 201 {
		t.Fatalf("release: %d %s", r.Status, r.Body)
	}
	r = x.raw("GET", path, res.Token, nil, nil)
	if r.Status != 200 || r.Header.Get("X-RA-Tester") != "1" || r.Header.Get("X-RA-Build-Id") != fmt.Sprint(b) {
		t.Fatalf("download: %d %v", r.Status, r.Header)
	}
	raw, _ := base64.StdEncoding.DecodeString(r.Header.Get("X-RA-Receipt"))
	var s rarxai.Signed
	x.must(json.Unmarshal(raw, &s))
	bld, err := x.svc.getBuild(x.ctx, b)
	x.must(err)
	if fmt.Sprint(len(r.Body)) != fmt.Sprint(bld.Size) {
		t.Fatalf("size %d", len(r.Body))
	}
	man := &rarxai.Manifest{AppID: bld.AppID, Version: bld.Version, Build: bld.BuildNum}
	man.Integrity.PayloadRoot = bld.PayloadRoot
	rc, err := rarxai.VerifyReceipt([]ed25519.PublicKey{pub}, &s, man)
	x.must(err)
	if !rc.Tester || rc.StoreBuild != b || rc.ReviewedMs != 0 {
		t.Fatalf("receipt %+v", rc)
	}
	// not a tester: 404
	x.ce.verifyEmail(x.user("nobody@example.com"))
	res2, err := x.svc.Login(x.ctx, LoginInput{Email: "nobody@example.com", Password: testPW, IP: "198.51.100.9"})
	x.must(err)
	if r := x.raw("GET", path, res2.Token, nil, nil); r.Status != 404 {
		t.Fatalf("stranger: %d", r.Status)
	}
	// the developer's tester list shows the release and the verified-email rule
	r = x.call("GET", fmt.Sprintf("/v1/dev/apps/%d/testers", x.ce.app.ID), dev, nil)
	if r.Status != 200 || r.JSON()["verifiedEmailRequired"] != true || len(r.JSON()["releases"].([]interface{})) != 1 {
		t.Fatalf("%s", r.Body)
	}
}
