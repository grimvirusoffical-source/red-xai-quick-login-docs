package racore

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type xapi struct {
	*apiEnv
	ce   *catEnv
	note *RecordingNotifier
}

func newXAPI(t *testing.T, mod ...func(*Config)) *xapi {
	note := &RecordingNotifier{}
	sink := &logSink{}
	all := append([]func(*Config){func(c *Config) { c.Notifier = note; c.Logf = sink.Printf }}, mod...)
	ce := newCatEnv(t, all...)
	srv := httptest.NewServer(ce.svc.Handler())
	t.Cleanup(srv.Close)
	return &xapi{apiEnv: &apiEnv{buildEnv: ce.buildEnv, srv: srv, logs: sink}, ce: ce, note: note}
}

// session signs in over the service and returns the session bearer, with 2FA done and fresh.
func (x *xapi) session(email string) string {
	x.t.Helper()
	res, err := x.svc.Login(x.ctx, LoginInput{Email: email, Password: testPW, IP: "198.51.100.9"})
	x.must(err)
	sess, acct, err := x.svc.SessionFromToken(x.ctx, res.Token)
	x.must(err)
	if res.Step == StepTOTP {
		x.clk.Advance(31 * time.Second)
		x.must(x.svc.CompleteTOTP(x.ctx, sess, x.code(acct.ID)))
	}
	x.fresh2(res.Token, acct.ID)
	return res.Token
}

func (x *xapi) fresh2(tok string, acct int64) {
	x.t.Helper()
	x.clk.Advance(31 * time.Second)
	r := x.call("POST", "/v1/2fa/step-up", tok, map[string]string{"code": x.code(acct)})
	if r.Status != 204 {
		x.t.Fatalf("step-up: %d %s", r.Status, r.Body)
	}
}

// pat creates a profile token over HTTP.
func (x *xapi) pat(sessTok, app string, scopes ...string) (string, int64) {
	x.t.Helper()
	r := x.call("POST", "/v1/tokens", sessTok, map[string]interface{}{"name": "t", "app": app, "scopes": scopes,
		"expiresAt": x.clk.Now().Add(48 * time.Hour).Format(time.RFC3339)})
	if r.Status != 201 {
		x.t.Fatalf("create token: %d %s", r.Status, r.Body)
	}
	j := r.JSON()
	return j["token"].(string), int64(j["info"].(map[string]interface{})["id"].(float64))
}

func TestHTTPNewRoutesNeedAuth(t *testing.T) {
	x := newXAPI(t)
	routes := []struct{ m, p string }{
		{"POST", "/v1/2fa/recovery-code"}, {"GET", "/v1/2fa/recovery-codes"}, {"POST", "/v1/2fa/recovery-codes"},
		{"GET", "/v1/recovery/requests"}, {"POST", "/v1/recovery/requests/1/decision"}, {"POST", "/v1/recovery/requests/1/cancel"},
		{"POST", "/v1/tokens"}, {"GET", "/v1/tokens"}, {"DELETE", "/v1/tokens/1"}, {"GET", "/v1/token/whoami"},
		{"POST", "/v1/dev/apps"}, {"GET", "/v1/dev/apps"}, {"GET", "/v1/dev/apps/1"}, {"PUT", "/v1/dev/apps/1/listing"},
		{"GET", "/v1/dev/apps/1/versions"}, {"POST", "/v1/dev/apps/1/submit"}, {"GET", "/v1/dev/versions/1"}, {"POST", "/v1/dev/versions/1/withdraw"},
		{"GET", "/v1/review/queue"}, {"POST", "/v1/review/versions/1/decision"},
	}
	for _, rt := range routes {
		for _, tok := range []string{"", "garbage", "ra_sess_nope", "ra_pat_" + strings.Repeat("a", 43), "ra_sk_live_" + strings.Repeat("a", 43)} {
			r := x.call(rt.m, rt.p, tok, nil)
			if r.Status != 401 && r.Status != 429 {
				t.Errorf("%s %s with %q: %d", rt.m, rt.p, tok, r.Status)
			}
		}
	}
	// public routes work without any token; a bad token on a public route is a 401, not silence
	if r := x.call("GET", "/v1/catalog/genres", "", nil); r.Status != 200 {
		t.Fatal(r.Status)
	}
	if r := x.call("GET", "/v1/catalog/apps", "", nil); r.Status != 200 || strings.TrimSpace(string(r.Body)) != "[]" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/catalog/apps", "garbage", nil); r.Status != 401 {
		t.Fatal(r.Status)
	}
}

func TestHTTPTokensAreIsolatedFromSessionAndKeyRoutes(t *testing.T) {
	x := newXAPI(t)
	sess := x.session("dev@example.com")
	pat, _ := x.pat(sess, AppStore, "*")
	// a token with FULL scope still cannot reach any session-only or key-only route
	for _, rt := range []struct{ m, p string }{
		{"GET", "/v1/me"}, {"POST", "/v1/tokens"}, {"GET", "/v1/tokens"}, {"DELETE", "/v1/tokens/1"}, {"POST", "/v1/keys"}, {"GET", "/v1/keys"},
		{"POST", "/v1/2fa/enroll"}, {"POST", "/v1/2fa/confirm"}, {"POST", "/v1/2fa/recovery-codes"}, {"POST", "/v1/2fa/step-up"},
		{"GET", "/v1/builds"}, {"GET", "/v1/context"}, {"POST", "/v1/uploads"}, {"GET", "/v1/team"}, {"POST", "/v1/recovery/requests/1/decision"},
	} {
		if r := x.call(rt.m, rt.p, pat, nil); r.Status != 401 {
			t.Errorf("token reached %s %s: %d", rt.m, rt.p, r.Status)
		}
	}
	// and a session or an API key is not a token
	if r := x.call("GET", "/v1/token/whoami", sess, nil); r.Status != 401 {
		t.Fatal(r.Status)
	}
	if r := x.call("GET", "/v1/token/whoami", x.secret, nil); r.Status != 401 {
		t.Fatal(r.Status)
	}
	if r := x.call("GET", "/v1/dev/apps", x.secret, nil); r.Status != 401 {
		t.Fatalf("an API key reached a store route: %d", r.Status)
	}
	// whoami never returns the secret or hash
	r := x.call("GET", "/v1/token/whoami", pat, nil)
	if r.Status != 200 || bytes.Contains(r.Body, []byte(pat[7:])) || bytes.Contains(r.Body, []byte("argon2")) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if j := r.JSON(); j["app"] != AppStore || j["scopes"].([]interface{})[0] != "*" {
		t.Fatalf("%v", j)
	}
	// a token of another app is refused on store routes
	other, _ := x.pat(sess, AppRedXDB, "redxdb.read")
	if r := x.call("GET", "/v1/dev/apps", other, nil); r.Status != 403 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestHTTPTokenCreationOverHTTPNeedsFreshStepUp(t *testing.T) {
	x := newXAPI(t)
	sess := x.session("dev@example.com")
	x.clk.Advance(10 * time.Minute)
	body := map[string]interface{}{"name": "t", "app": AppStore, "scopes": []string{"store.read"}, "expiresAt": x.clk.Now().Add(time.Hour).Format(time.RFC3339)}
	if r := x.call("POST", "/v1/tokens", sess, body); r.Status != 403 || r.JSON()["error"] != "step_up_required" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	body["expiresAt"] = "tomorrow"
	if r := x.call("POST", "/v1/tokens", sess, body); r.Status != 400 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// list and revoke over HTTP
	_, id := x.pat(x.session("dev@example.com"), AppStore, "store.read")
	r := x.call("GET", "/v1/tokens", sess, nil)
	if r.Status != 200 || bytes.Contains(r.Body, []byte("hash")) || bytes.Contains(r.Body, []byte("argon2")) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("DELETE", "/v1/tokens/"+itoa(id), sess, nil); r.Status != 204 {
		t.Fatalf("%d", r.Status)
	}
}

func TestHTTPDeveloperFlowWithTokenAndReviewerSession(t *testing.T) {
	x := newXAPI(t)
	dev := x.session("dev@example.com")
	pat, _ := x.pat(dev, AppStore, "store.read", "store.listings.write", "store.builds.read", "store.builds.submit")
	// create + list + edit
	r := x.call("POST", "/v1/dev/apps", pat, map[string]string{"appId": "com.acme.http", "name": "Http Game"})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	appID := int64(r.JSON()["id"].(float64))
	path := "/v1/dev/apps/" + itoa(appID)
	if r := x.call("PUT", path+"/listing", pat, map[string]interface{}{"tagline": "fun", "description": "A description that is long enough.", "genres": []string{"puzzle"},
		"ageRating": "everyone", "bogus": 1}); r.Status != 400 {
		t.Fatalf("unknown fields must be refused: %d", r.Status)
	}
	if r := x.call("PUT", path+"/listing", pat, map[string]interface{}{"tagline": "fun", "description": "A description that is long enough.", "genres": []string{"puzzle"},
		"ageRating": "everyone"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/dev/apps", pat, nil); r.Status != 200 || !bytes.Contains(r.Body, []byte("com.acme.http")) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// a token cannot do what it was not given
	readOnly, _ := x.pat(dev, AppStore, "store.read")
	if r := x.call("POST", "/v1/dev/apps", readOnly, map[string]string{"appId": "com.acme.nope", "name": "Nope"}); r.Status != 403 || r.JSON()["error"] != "scope_denied" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// a build, then submit over HTTP
	id := x.send(x.goodPkg("com.acme.http", 1), nil)
	res, err := x.svc.CommitUpload(x.ctx, x.auth, id)
	x.must(err)
	// fast review and paid confirmations are never available to a token
	r = x.call("POST", path+"/submit", pat, map[string]interface{}{"buildId": res.Build.ID, "fastReview": true})
	if r.Status != 403 || r.JSON()["error"] != "interactive_only" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r = x.call("POST", path+"/submit", pat, map[string]interface{}{"buildId": res.Build.ID, "confirmPaid": true})
	if r.Status != 403 || r.JSON()["error"] != "interactive_only" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r = x.call("POST", path+"/submit", pat, map[string]interface{}{"buildId": res.Build.ID})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	verID := int64(r.JSON()["id"].(float64))
	// not visible yet, then scanned
	if r := x.call("GET", "/v1/catalog/apps", "", nil); strings.TrimSpace(string(r.Body)) != "[]" {
		t.Fatalf("%s", r.Body)
	}
	n, err := x.svc.RunPendingScans(x.ctx)
	x.must(err)
	if n < 1 {
		t.Fatal("scan did not run")
	}
	// the dev token sees the status with the scan
	r = x.call("GET", "/v1/dev/versions/"+itoa(verID), pat, nil)
	if r.Status != 200 || !bytes.Contains(r.Body, []byte(`"in_review"`)) || !bytes.Contains(r.Body, []byte("not antivirus")) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// the dev and a dev token cannot review
	if r := x.call("GET", "/v1/review/queue", dev, nil); r.Status != 403 {
		t.Fatalf("%d", r.Status)
	}
	if r := x.call("GET", "/v1/review/queue", pat, nil); r.Status != 403 {
		t.Fatalf("a token without the review scope reached the queue: %d", r.Status)
	}
	// the reviewer (admin) session decides, with a fresh step-up
	rev := x.session("rev@example.com")
	r = x.call("GET", "/v1/review/queue", rev, nil)
	if r.Status != 200 || !bytes.Contains(r.Body, []byte("com.acme.http")) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	x.clk.Advance(10 * time.Minute)
	dec := map[string]string{"result": "approve", "code": "other", "reason": "checked it", "ratingConfirmed": "everyone"}
	if r := x.call("POST", "/v1/review/versions/"+itoa(verID)+"/decision", rev, dec); r.Status != 403 || r.JSON()["error"] != "step_up_required" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	x.fresh2(rev, x.ce.reviewer.ID)
	if r := x.call("POST", "/v1/review/versions/"+itoa(verID)+"/decision", rev, dec); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// now public
	r = x.call("GET", "/v1/catalog/apps?q=http&genre=puzzle", "", nil)
	if r.Status != 200 || !bytes.Contains(r.Body, []byte("com.acme.http")) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var list []CatalogView
	json.Unmarshal(r.Body, &list)
	if r := x.call("GET", "/v1/catalog/apps/"+itoa(list[0].ID), "", nil); r.Status != 200 {
		t.Fatal(r.Status)
	}
	if r := x.call("GET", "/v1/catalog/apps?genre=bogus", "", nil); r.Status != 400 {
		t.Fatal(r.Status)
	}
	// the token use was audited
	found := false
	for _, v := range x.st.Dump() {
		if strings.Contains(v, "token.use") && strings.Contains(v, "store.builds.submit") {
			found = true
		}
	}
	if !found {
		t.Fatal("token use not in the audit log")
	}
	// and other teams cannot see the dev's app or versions
	other := x.ce.user("o@example.com")
	other = x.ce.grant(other, RoleDev)
	x.ce.must(func() error {
		s, _ := x.ce.login("o@example.com")
		x.ce.enroll(s)
		a, _ := x.svc.Account(x.ctx, other.ID)
		_, err := x.svc.CreateTeam(x.ctx, a, "O", 2)
		return err
	}())
	os := x.session("o@example.com")
	if r := x.call("GET", path, os, nil); r.Status != 404 {
		t.Fatalf("%d", r.Status)
	}
	if r := x.call("GET", "/v1/dev/versions/"+itoa(verID), os, nil); r.Status != 404 {
		t.Fatalf("%d", r.Status)
	}
}

func TestHTTPFastReviewNeedsFreshSessionAndPayments(t *testing.T) {
	x := newXAPI(t)
	dev := x.session("dev@example.com")
	id := x.send(x.goodPkg("com.acme.drift", 1), nil)
	res, _ := x.svc.CommitUpload(x.ctx, x.auth, id)
	path := "/v1/dev/apps/" + itoa(x.ce.app.ID) + "/submit"
	x.clk.Advance(10 * time.Minute)
	if r := x.call("POST", path, dev, map[string]interface{}{"buildId": res.Build.ID, "fastReview": true}); r.Status != 403 || r.JSON()["error"] != "step_up_required" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	x.fresh2(dev, x.lead.ID)
	r := x.call("POST", path, dev, map[string]interface{}{"buildId": res.Build.ID, "fastReview": true})
	if r.Status != 201 || r.JSON()["fastReview"] != true {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if len(x.ce.pay.auth) != 1 || x.ce.pay.auth[0].Kind != "fast_review" {
		t.Fatalf("%+v", x.ce.pay.auth)
	}
}

func TestHTTPAdminTokenLosesAdminScopeWhenDemoted(t *testing.T) {
	x := newXAPI(t)
	rev := x.session("rev@example.com")
	pat, _ := x.pat(rev, AppStore, "store.review")
	if r := x.call("GET", "/v1/review/queue", pat, nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	x.ce.must(x.svc.put(x.ctx, fAccounts, "Account", x.ce.reviewer.ID, func() *Account {
		a, _ := x.svc.Account(x.ctx, x.ce.reviewer.ID)
		a.Roles = []string{RoleUser}
		return a
	}(), nil))
	if r := x.call("GET", "/v1/review/queue", pat, nil); r.Status != 403 {
		t.Fatalf("a demoted admin's token still reviews: %d %s", r.Status, r.Body)
	}
}

func TestHTTPRecoveryCodesAndEnrolOnlySession(t *testing.T) {
	x := newXAPI(t)
	// a user enrols over HTTP and gets codes once
	u := x.ce.user("lost@example.com")
	_ = u
	res, err := x.svc.Login(x.ctx, LoginInput{Email: "lost@example.com", Password: testPW, IP: "198.51.100.9"})
	x.must(err)
	tok := res.Token
	r := x.call("POST", "/v1/2fa/enroll", tok, nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	secret, _ := DecodeTOTPSecret(r.JSON()["secret"].(string))
	acct, _ := x.svc.Account(x.ctx, u.ID)
	x.secrets[acct.ID] = secret
	r = x.call("POST", "/v1/2fa/confirm", tok, map[string]string{"code": x.code(acct.ID)})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	codes := r.JSON()["recoveryCodes"].([]interface{})
	if len(codes) != 10 {
		t.Fatalf("%d codes", len(codes))
	}
	// codes are not in any later response
	if r := x.call("GET", "/v1/2fa/recovery-codes", tok, nil); r.Status != 200 || r.JSON()["remaining"] != float64(10) || bytes.Contains(r.Body, []byte(codes[0].(string))) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// a new password-only login, then a recovery code: enrol-only, not signed in
	res2, _ := x.svc.Login(x.ctx, LoginInput{Email: "lost@example.com", Password: testPW, IP: "198.51.100.9"})
	if res2.Step != StepTOTP {
		t.Fatal(res2.Step)
	}
	r = x.call("POST", "/v1/2fa/recovery-code", res2.Token, map[string]string{"code": codes[0].(string)})
	if r.Status != 200 || r.JSON()["step"] != StepEnroll {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("POST", "/v1/keys", res2.Token, map[string]string{"name": "x"}); r.Status != 403 {
		t.Fatalf("a recovery-code session reached a signed-in route: %d", r.Status)
	}
	if r := x.call("POST", "/v1/tokens", res2.Token, map[string]interface{}{"name": "x", "app": AppStore, "scopes": []string{"store.read"}}); r.Status != 403 {
		t.Fatalf("a recovery-code session minted a token: %d", r.Status)
	}
	// the same code is spent
	res3, _ := x.svc.Login(x.ctx, LoginInput{Email: "lost@example.com", Password: testPW, IP: "198.51.100.9"})
	if r := x.call("POST", "/v1/2fa/recovery-code", res3.Token, map[string]string{"code": codes[0].(string)}); r.Status != 401 && r.Status != 403 {
		t.Fatalf("reused code: %d %s", r.Status, r.Body)
	}
}

func TestHTTPDelayedRecovery(t *testing.T) {
	x := newXAPI(t)
	own, _ := x.ce.owner()
	lost, _ := x.ce.dev("lost@example.com")
	req := func() resp {
		return x.call("POST", "/v1/recovery/request", "", map[string]string{"email": "lost@example.com", "password": testPW, "note": "lost my phone"})
	}
	if r := x.call("POST", "/v1/recovery/request", "", map[string]string{"email": "lost@example.com", "password": "wrong password"}); r.Status != 401 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r := req()
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	claim := r.JSON()["claim"].(string)
	notice, ok := x.note.Last("recovery.requested")
	if !ok || notice.CancelToken == "" {
		t.Fatal("the account holder was not warned")
	}
	if bytes.Contains(r.Body, []byte(notice.CancelToken)) {
		t.Fatal("the cancel secret was shown to the requester")
	}
	reqID := int64(r.JSON()["request"].(map[string]interface{})["id"].(float64))
	comp := map[string]string{"email": "lost@example.com", "password": testPW, "claim": claim}
	if r := x.call("POST", "/v1/recovery/complete", "", comp); r.Status == 200 {
		t.Fatal("recovery completed without approval")
	}
	if r := req(); r.Status != 409 {
		t.Fatalf("a second open request: %d", r.Status)
	}
	// only the owner sees and decides requests
	if r := x.call("GET", "/v1/recovery/requests", x.session("dev@example.com"), nil); r.Status == 200 && bytes.Contains(r.Body, []byte(`"id"`)) {
		t.Fatalf("a non-owner saw recovery requests: %s", r.Body)
	}
	osess := x.session("owner@example.com")
	if r := x.call("GET", "/v1/recovery/requests", osess, nil); r.Status != 200 || !bytes.Contains(r.Body, []byte(`"pending"`)) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// signing in as the holder with the authenticator cancels the request: the holder still has
	// the device, so nothing needs recovering. Then start a fresh one.
	x.session("lost@example.com")
	if r := x.call("GET", "/v1/recovery/requests", osess, nil); bytes.Contains(r.Body, []byte(`"cancelled"`)) == false {
		t.Fatalf("expected the holder's own sign-in to cancel the request: %s", r.Body)
	}
	r = req()
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	claim = r.JSON()["claim"].(string)
	comp["claim"] = claim
	reqID = int64(r.JSON()["request"].(map[string]interface{})["id"].(float64))
	if r := x.call("POST", "/v1/recovery/requests/"+itoa(reqID)+"/decision", osess, map[string]interface{}{"approve": true, "note": "verified by phone"}); r.Status != 200 {
		// the session's step-up may be stale
		x.fresh2(osess, own.ID)
		if r := x.call("POST", "/v1/recovery/requests/"+itoa(reqID)+"/decision", osess, map[string]interface{}{"approve": true, "note": "verified by phone"}); r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	}
	if r := x.call("POST", "/v1/recovery/complete", "", comp); r.Status == 200 {
		t.Fatal("completed before the waiting period ended")
	}
	x.clk.Advance(7*24*time.Hour + time.Minute)
	r = x.call("POST", "/v1/recovery/complete", "", comp)
	if r.Status != 200 || r.JSON()["step"] != StepEnroll {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	enrolTok := r.JSON()["token"].(string)
	if r := x.call("POST", "/v1/keys", enrolTok, map[string]string{"name": "x"}); r.Status != 403 {
		t.Fatalf("recovery handed out a full session: %d", r.Status)
	}
	// a new authenticator, and only then is the account whole again
	r = x.call("POST", "/v1/2fa/enroll", enrolTok, nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	secret, _ := DecodeTOTPSecret(r.JSON()["secret"].(string))
	x.secrets[lost.ID] = secret
	x.clk.Advance(31 * time.Second)
	r = x.call("POST", "/v1/2fa/confirm", enrolTok, map[string]string{"code": x.code(lost.ID)})
	if r.Status != 200 || r.JSON()["step"] != StepOK || len(r.JSON()["recoveryCodes"].([]interface{})) != 10 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// the claim is single use
	if r := x.call("POST", "/v1/recovery/complete", "", comp); r.Status == 200 {
		t.Fatal("claim reused")
	}
}

func TestHTTPRecoveryCancelFromEmail(t *testing.T) {
	x := newXAPI(t)
	x.ce.owner()
	x.ce.dev("lost@example.com")
	r := x.call("POST", "/v1/recovery/request", "", map[string]string{"email": "lost@example.com", "password": testPW})
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	notice, _ := x.note.Last("recovery.requested")
	if r := x.call("POST", "/v1/recovery/cancel", "", map[string]string{"token": "ra_rcancel_" + strings.Repeat("z", 43)}); r.Status != 404 {
		t.Fatalf("%d", r.Status)
	}
	if r := x.call("POST", "/v1/recovery/cancel", "", map[string]string{"token": notice.CancelToken}); r.Status != 204 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if _, ok := x.note.Last("recovery.cancelled"); !ok {
		t.Fatal("no confirmation notice")
	}
	if r := x.call("POST", "/v1/recovery/cancel", "", map[string]string{"token": notice.CancelToken}); r.Status != 404 {
		t.Fatalf("a spent cancel token: %d", r.Status)
	}
}

func TestHTTPRecoveryNeedsNotifier(t *testing.T) {
	x := newXAPI(t, func(c *Config) { c.Notifier = nil })
	x.ce.dev("lost@example.com")
	r := x.call("POST", "/v1/recovery/request", "", map[string]string{"email": "lost@example.com", "password": testPW})
	if r.Status != 503 || r.JSON()["error"] != "recovery_unavailable" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}
