package racore

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rottenapple/rarxai"
)

// The download carries a review receipt for exactly the served build; revoking the build, the app or the
// signing certificate stops downloads and shows up in the signed status ticket; lifting restores it.
func TestReceiptsRevocationAndStatusTicket(t *testing.T) {
	w, err := NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	srv := httptest.NewServer(w.Svc.Handler())
	defer srv.Close()
	ctx := context.Background()
	pins := []ed25519.PublicKey{w.StorePub}
	quiet := w.Apps["Quiet Notes"]
	tok := demoLogin(t, srv.URL, w.Emails.User, w.Password)
	req, _ := http.NewRequest("POST", srv.URL+"/v1/catalog/apps/"+itoa(quiet)+"/claim", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+tok)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("claim: %v %v", err, resp)
	}
	get := func() (*http.Response, []byte) {
		req, _ := http.NewRequest("GET", srv.URL+"/v1/catalog/apps/"+itoa(quiet)+"/download", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, b
	}
	resp, body := get()
	if resp.StatusCode != 200 {
		t.Fatalf("download %d %s", resp.StatusCode, body)
	}
	pkg, err := rarxai.Parse(strings.NewReader(string(body)), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(resp.Header.Get("X-RA-Receipt"))
	if err != nil || len(raw) == 0 {
		t.Fatalf("no receipt header: %v", resp.Header)
	}
	var signed rarxai.Signed
	if err := json.Unmarshal(raw, &signed); err != nil {
		t.Fatal(err)
	}
	rc, err := rarxai.VerifyReceipt(pins, &signed, pkg.Manifest)
	if err != nil {
		t.Fatalf("receipt does not match the served package: %v", err)
	}
	if rc.ReviewedMs == 0 {
		t.Fatal("receipt has no review time")
	}
	status := func() *rarxai.StatusTicket {
		r, err := http.Get(srv.URL + "/v1/status")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var s rarxai.Signed
		if r.StatusCode != 200 || json.NewDecoder(r.Body).Decode(&s) != nil {
			t.Fatalf("status %d", r.StatusCode)
		}
		tk, err := rarxai.VerifyStatus(pins, &s)
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	if tk := status(); len(tk.RevokedApps)+len(tk.RevokedBuilds)+len(tk.RevokedCerts) != 0 {
		t.Fatalf("fresh store has revocations: %+v", tk)
	}
	owner, err := w.Svc.AccountByEmail(ctx, w.Emails.Owner)
	if err != nil {
		t.Fatal(err)
	}
	// bad input
	for _, c := range [][3]string{{"cert", "nothex", "malware found"}, {"app", "Not An Id", "malware found"}, {"thing", "x", "malware"}, {"app", pkg.Manifest.AppID, "x"}} {
		if _, err := w.Svc.Revoke(ctx, owner.ID, "", c[0], c[1], c[2]); err == nil {
			t.Fatalf("revoke %v accepted", c)
		}
	}
	for _, c := range []struct{ kind, value string }{
		{RevokeBuild, pkg.Manifest.Integrity.PayloadRoot},
		{RevokeApp, pkg.Manifest.AppID},
		{RevokeCert, pkg.Manifest.Signer.CertFingerprint},
	} {
		rv, err := w.Svc.Revoke(ctx, owner.ID, "", c.kind, c.value, "malware found in review")
		if err != nil {
			t.Fatal(err)
		}
		again, err := w.Svc.Revoke(ctx, owner.ID, "", c.kind, c.value, "second click")
		if err != nil || again.ID != rv.ID {
			t.Fatalf("revoking twice is not idempotent: %v", err)
		}
		if r, b := get(); r.StatusCode != 410 || !strings.Contains(string(b), "revoked") {
			t.Fatalf("%s revoked but still downloadable: %d %s", c.kind, r.StatusCode, b)
		}
		tk := status()
		if tk.RevokedReason(pkg.Manifest.AppID, pkg.Manifest.Integrity.PayloadRoot, []string{pkg.Manifest.Signer.CertFingerprint}) == "" {
			t.Fatalf("%s not in the status ticket", c.kind)
		}
		if c.kind == RevokeCert && !w.Svc.revoked(c.value) {
			t.Fatal("upload check does not see the revoked certificate")
		}
		if _, err := w.Svc.LiftRevocation(ctx, owner.ID, "", rv.ID, ""); err == nil {
			t.Fatal("lift without a reason accepted")
		}
		if _, err := w.Svc.LiftRevocation(ctx, owner.ID, "", rv.ID, "false positive, rescanned"); err != nil {
			t.Fatal(err)
		}
		if r, _ := get(); r.StatusCode != 200 {
			t.Fatalf("lifted %s still refused: %d", c.kind, r.StatusCode)
		}
	}
	// every change is in the hash-chained owner audit log, and the chain still verifies
	l, err := w.Svc.OwnerAuditLog(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range l {
		if strings.HasPrefix(e.Kind, "revoke.") {
			n++
		}
	}
	if n != 6 {
		t.Fatalf("want 6 revoke audit entries, got %d", n)
	}
	if rep, err := w.Svc.VerifyOwnerAudit(ctx); err != nil || !rep.OK {
		t.Fatalf("audit chain: %+v %v", rep, err)
	}
}

func TestStatusAndReceiptsNeedAStoreKey(t *testing.T) {
	e := newEnv(t)
	if _, err := e.svc.StatusTicket(e.ctx); err == nil {
		t.Fatal("status ticket without a store key")
	}
	if r, err := e.svc.receiptFor(&AppVersion{}, &Build{}, ""); r != nil || err != nil {
		t.Fatal("receipt without a store key")
	}
}

func TestOwnerRevocationAndKillSwitchRoutes(t *testing.T) {
	x, tok, o := ownerXAPI(t)
	// closed to everyone else
	x.admin("staff@example.com")
	adm := x.session("staff@example.com")
	for _, rt := range []struct{ m, p string }{{"GET", "/v1/owner/panel/revocations"}, {"POST", "/v1/owner/panel/revocations"},
		{"POST", "/v1/owner/panel/revocations/1/lift"}, {"GET", "/v1/owner/panel/kill-switches"}, {"PUT", "/v1/owner/panel/kill-switches"}} {
		if r := x.call(rt.m, rt.p, adm, map[string]string{}); r.Status != 403 && r.Status != 429 {
			t.Errorf("admin %s %s: %d", rt.m, rt.p, r.Status)
		}
		if r := x.call(rt.m, rt.p, "", map[string]string{}); r.Status != 401 {
			t.Errorf("anonymous %s %s: %d", rt.m, rt.p, r.Status)
		}
	}
	x.fresh2(tok, o.ID)
	r := x.call("POST", "/v1/owner/panel/revocations", tok, map[string]string{"kind": "app", "value": "com.bad.app", "reason": "ships a stealer"})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/owner/panel/revocations", tok, nil); r.Status != 200 || !strings.Contains(string(r.Body), "com.bad.app") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// kill switches: sign-ups off refuses new accounts with 503, then on again
	x.fresh2(tok, o.ID)
	if r := x.call("PUT", "/v1/owner/panel/kill-switches", tok, map[string]interface{}{"off": []string{"signups", "bogus"}, "reason": "spam wave"}); r.Status != 400 {
		t.Fatalf("unknown switch: %d %s", r.Status, r.Body)
	}
	if r := x.call("PUT", "/v1/owner/panel/kill-switches", tok, map[string]interface{}{"off": []string{"signups", "uploads", "payments", "ads", "music"}, "reason": "spam wave"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if _, err := x.svc.SignupAccepting(x.ctx, "new@example.com", testPW, "203.0.113.9", Band18Plus, x.svc.CurrentTerms().Version); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("sign-up while paused: %v", err)
	}
	if _, err := x.svc.InitUpload(x.ctx, &KeyAuth{}, 10, strings.Repeat("a", 64)); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("upload while paused: %v", err)
	}
	if _, err := x.svc.runOrder(x.ctx, orderSpec{}); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("order while paused: %v", err)
	}
	if ad, err := x.svc.ServeAd(x.ctx, nil, PlaceSide); ad != nil || err != nil {
		t.Fatalf("ads paused should serve nothing: %v %v", ad, err)
	}
	if _, _, err := x.svc.Play(x.ctx, nil, 1); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("music while paused: %v", err)
	}
	x.fresh2(tok, o.ID)
	if r := x.call("PUT", "/v1/owner/panel/kill-switches", tok, map[string]interface{}{"off": []string{}, "reason": "over"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if _, err := x.svc.SignupAccepting(x.ctx, "new@example.com", testPW, "203.0.113.9", Band18Plus, x.svc.CurrentTerms().Version); err != nil {
		t.Fatalf("sign-up after resuming: %v", err)
	}
	if r := x.call("GET", "/v1/owner/panel/audit", tok, nil); !strings.Contains(string(r.Body), "system.kill_switches") || !strings.Contains(string(r.Body), "revoke.app") {
		t.Fatalf("not audited: %s", r.Body)
	}
}

func TestAddOwnerOnlyFromTheAllowlist(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.OwnerAllowlist = append([]string{"owner@example.com"}, DefaultOwnerAllowlist...) })
	if _, err := e.svc.AddOwner(e.ctx, "support@infected-nation.com", testPW); err == nil {
		t.Fatal("added an owner before the first one exists")
	}
	if _, err := e.svc.BootstrapOwner(e.ctx, "owner@example.com", testPW); err != nil {
		t.Fatal(err)
	}
	wantCode(t, func() error { _, err := e.svc.AddOwner(e.ctx, "someone@example.com", testPW); return err }(), 403, "not_on_allowlist")
	a, err := e.svc.AddOwner(e.ctx, "support@infected-nation.com", testPW)
	if err != nil || !a.HasRole(RoleOwner) {
		t.Fatalf("support owner: %v", err)
	}
	wantCode(t, func() error { _, err := e.svc.AddOwner(e.ctx, "support@infected-nation.com", testPW); return err }(), 409, "already_owner")
	// an existing user account is promoted only with its own password
	e.user("grimvirusoffical@gmail.com")
	wantCode(t, func() error {
		_, err := e.svc.AddOwner(e.ctx, "grimvirusoffical@gmail.com", "wrong password 123")
		return err
	}(), 401, "unauthorized")
	b, err := e.svc.AddOwner(e.ctx, "grimvirusoffical@gmail.com", testPW)
	if err != nil || !b.HasRole(RoleOwner) {
		t.Fatalf("promote: %v", err)
	}
	// the added owner reaches the panel only after enrolling an authenticator (OwnerGate)
	sess, acct := e.login("support@infected-nation.com")
	if err := e.svc.OwnerGate(e.ctx, sess, acct); err == nil {
		t.Fatal("owner panel open without an authenticator")
	}
	e.enroll(sess)
	sess, acct = e.login("support@infected-nation.com")
	if err := e.svc.OwnerGate(e.ctx, sess, acct); err != nil {
		t.Fatalf("second owner refused: %v", err)
	}
	// owners cannot moderate each other
	osess, oacct := e.login("owner@example.com")
	if _, err := e.svc.Moderate(e.ctx, oacct, osess, ModRequest{Command: CmdBan, Account: acct.ID, Reason: "test"}); err == nil {
		t.Fatal("one owner banned another")
	}
}
