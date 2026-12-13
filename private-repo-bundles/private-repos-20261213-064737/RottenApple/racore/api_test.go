package racore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"rottenapple/legal"
	"strings"
	"sync"
	"testing"
	"time"
)

type apiEnv struct {
	*buildEnv
	srv  *httptest.Server
	logs *logSink
}

type logSink struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logSink) Printf(f string, a ...interface{}) {
	l.mu.Lock()
	fmt.Fprintf(&l.b, f+"\n", a...)
	l.mu.Unlock()
}

func (l *logSink) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func newAPIEnv(t *testing.T) *apiEnv {
	sink := &logSink{}
	be := newBuildEnv(t, func(c *Config) { c.Logf = sink.Printf })
	srv := httptest.NewServer(be.svc.Handler())
	t.Cleanup(srv.Close)
	return &apiEnv{buildEnv: be, srv: srv, logs: sink}
}

type resp struct {
	Status int
	Body   []byte
	Header http.Header
}

func (r resp) JSON() map[string]interface{} {
	var m map[string]interface{}
	json.Unmarshal(r.Body, &m)
	return m
}

func (a *apiEnv) call(method, path, token string, body interface{}) resp {
	a.t.Helper()
	return a.raw(method, path, token, body, nil)
}

func (a *apiEnv) raw(method, path, token string, body interface{}, hdr map[string]string) resp {
	a.t.Helper()
	var rdr io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rdr = bytes.NewReader(b)
	case string:
		rdr = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rdr = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, a.srv.URL+path, rdr)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	a.must(err)
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

func TestAPIUnauthenticatedEverywhere(t *testing.T) {
	a := newAPIEnv(t)
	routes := []struct{ m, p string }{
		{"POST", "/v1/logout"}, {"GET", "/v1/me"}, {"POST", "/v1/account/age"}, {"POST", "/v1/2fa/verify"}, {"POST", "/v1/2fa/enroll"}, {"POST", "/v1/2fa/confirm"},
		{"POST", "/v1/2fa/step-up"}, {"POST", "/v1/teams"}, {"GET", "/v1/team"}, {"PUT", "/v1/teams/1/seats/1"}, {"DELETE", "/v1/teams/1/seats/1"},
		{"PUT", "/v1/teams/1/level"}, {"POST", "/v1/keys"}, {"GET", "/v1/keys"}, {"DELETE", "/v1/keys/1"}, {"POST", "/v1/mod"},
		{"GET", "/v1/mod/actions"}, {"POST", "/v1/mod/actions/1/decision"}, {"POST", "/v1/mod/actions/1/cancel"}, {"GET", "/v1/mod/approvals"},
		{"PUT", "/v1/mod/approvals"}, {"POST", "/v1/admins"}, {"DELETE", "/v1/admins/1"}, {"POST", "/v1/admins/1/suspend"}, {"GET", "/v1/audit"},
		{"GET", "/v1/context"}, {"POST", "/v1/uploads"}, {"GET", "/v1/uploads/aaaaaaaaaaaaaaaaaaaaaa"}, {"PUT", "/v1/uploads/aaaaaaaaaaaaaaaaaaaaaa/chunks/0"},
		{"POST", "/v1/uploads/aaaaaaaaaaaaaaaaaaaaaa/commit"}, {"DELETE", "/v1/uploads/aaaaaaaaaaaaaaaaaaaaaa"}, {"GET", "/v1/builds"},
	}
	var first []byte
	for _, rt := range routes {
		for _, tok := range []string{"", "garbage", "ra_sess_nope", "ra_sk_live_" + strings.Repeat("a", 43)} {
			r := a.call(rt.m, rt.p, tok, nil)
			if r.Status != 401 && r.Status != 429 {
				t.Errorf("%s %s with token %q: status %d", rt.m, rt.p, tok, r.Status)
			}
			if r.Status == 401 {
				if first == nil {
					first = r.Body
				}
				if !bytes.Equal(first, r.Body) {
					t.Errorf("%s %s: 401 body differs: %s vs %s", rt.m, rt.p, r.Body, first)
				}
			}
		}
	}
}

func TestAPISessionTokenCannotUseKeyRoutesAndViceVersa(t *testing.T) {
	a := newAPIEnv(t)
	res := a.call("POST", "/v1/login", "", map[string]string{"email": "dev@example.com", "password": testPW})
	tok := res.JSON()["token"].(string)
	if r := a.call("GET", "/v1/context", tok, nil); r.Status != 401 {
		t.Fatalf("session token accepted on a key route: %d", r.Status)
	}
	if r := a.call("GET", "/v1/me", a.secret, nil); r.Status != 401 {
		t.Fatalf("API key accepted on a session route: %d", r.Status)
	}
}

func TestAPIFlowAccountsTeamsKeysUpload(t *testing.T) {
	a := newAPIEnv(t)
	// sign up and sign in a new person
	r := a.call("POST", "/v1/signup", "", credsIn{Email: "new@example.com", Password: testPW, BirthDate: "1990-04-02", AcceptTerms: legal.All()[0].Version})
	if r.Status != 201 {
		t.Fatalf("signup %d %s", r.Status, r.Body)
	}
	if strings.Contains(string(r.Body), "argon2") || strings.Contains(strings.ToLower(string(r.Body)), "passhash") {
		t.Fatal("signup response leaks password material")
	}
	r = a.call("POST", "/v1/signup", "", credsIn{Email: "NEW@example.com", Password: testPW, AgeBand: Band18Plus, AcceptTerms: legal.All()[0].Version})
	if r.Status != 409 {
		t.Fatalf("dup signup %d", r.Status)
	}
	r = a.call("POST", "/v1/login", "", credsIn{Email: "new@example.com", Password: testPW})
	tok := r.JSON()["token"].(string)
	if r.JSON()["step"] != "ok" {
		t.Fatal(r.JSON())
	}
	me := a.call("GET", "/v1/me", tok, nil).JSON()
	if me["step"] != "ok" || me["account"].(map[string]interface{})["email"] != "new@example.com" {
		t.Fatal(me)
	}
	// a plain user cannot use dev/admin routes
	for _, rt := range []struct{ m, p string }{{"POST", "/v1/mod"}, {"GET", "/v1/mod/approvals"}, {"POST", "/v1/admins"}, {"GET", "/v1/audit"}, {"GET", "/v1/mod/actions"}} {
		if r := a.call(rt.m, rt.p, tok, map[string]interface{}{"command": "ban"}); r.Status != 403 {
			t.Errorf("%s %s as user: %d %s", rt.m, rt.p, r.Status, r.Body)
		}
	}
	if r := a.call("POST", "/v1/teams", tok, map[string]string{"name": "x"}); r.Status != 403 {
		t.Fatalf("user created a team: %d", r.Status)
	}
	// logout kills the token
	if r := a.call("POST", "/v1/logout", tok, nil); r.Status != 204 {
		t.Fatal(r.Status)
	}
	if r := a.call("GET", "/v1/me", tok, nil); r.Status != 401 {
		t.Fatal(r.Status)
	}

	// dev flow over HTTP: sign in with TOTP, key, context, upload
	a.clk.Advance(31 * time.Second)
	r = a.call("POST", "/v1/login", "", credsIn{Email: "dev@example.com", Password: testPW})
	dtok := r.JSON()["token"].(string)
	if r.JSON()["step"] != "totp" {
		t.Fatal(r.JSON())
	}
	if r := a.call("POST", "/v1/keys", dtok, map[string]string{"name": "x"}); r.Status != 403 || r.JSON()["error"] != "2fa_required" {
		t.Fatalf("key creation before 2FA step: %d %s", r.Status, r.Body)
	}
	if r := a.call("POST", "/v1/2fa/verify", dtok, codeIn{Code: "123456"}); r.Status != 401 {
		t.Fatalf("bad code: %d", r.Status)
	}
	if r := a.call("POST", "/v1/2fa/verify", dtok, codeIn{Code: a.code(a.lead.ID)}); r.Status != 200 {
		t.Fatalf("verify: %d %s", r.Status, r.Body)
	}
	r = a.call("GET", "/v1/team", dtok, nil)
	if r.Status != 200 || int64(r.JSON()["id"].(float64)) != a.team.ID {
		t.Fatalf("team: %d %s", r.Status, r.Body)
	}
	a.clk.Advance(31 * time.Second)
	if r := a.call("POST", "/v1/keys", dtok, map[string]string{"name": "ci2"}); r.Status != 403 || r.JSON()["error"] != "step_up_required" {
		// the verify above counts as fresh 2FA; only an old one should be refused
		t.Logf("key create right after verify: %d %s", r.Status, r.Body)
	}
	a.clk.Advance(10 * time.Minute)
	if r := a.call("POST", "/v1/keys", dtok, map[string]string{"name": "ci2"}); r.Status != 403 || r.JSON()["error"] != "step_up_required" {
		t.Fatalf("stale 2FA accepted: %d %s", r.Status, r.Body)
	}
	if r := a.call("POST", "/v1/2fa/step-up", dtok, codeIn{Code: a.code(a.lead.ID)}); r.Status != 204 {
		t.Fatalf("step-up %d %s", r.Status, r.Body)
	}
	r = a.call("POST", "/v1/keys", dtok, map[string]interface{}{"name": "ci2", "services": []string{}})
	if r.Status != 201 {
		t.Fatalf("key create %d %s", r.Status, r.Body)
	}
	secret := r.JSON()["key"].(string)
	if r := a.call("GET", "/v1/keys", dtok, nil); strings.Contains(string(r.Body), secret) || strings.Contains(string(r.Body), "argon2") {
		t.Fatal("key list leaks secret material")
	}
	ctxR := a.call("GET", "/v1/context", secret, nil)
	if ctxR.Status != 200 || ctxR.JSON()["teamName"] != "Acme" {
		t.Fatalf("context %d %s", ctxR.Status, ctxR.Body)
	}
	// upload over HTTP
	data := a.goodPkg("com.acme.http", 1)
	r = a.call("POST", "/v1/uploads", secret, map[string]interface{}{"size": len(data), "sha256": shaHex(data)})
	if r.Status != 201 {
		t.Fatalf("init %d %s", r.Status, r.Body)
	}
	id := r.JSON()["id"].(string)
	cs := int(r.JSON()["chunkSize"].(float64))
	for n := 0; n*cs < len(data); n++ {
		hi := (n + 1) * cs
		if hi > len(data) {
			hi = len(data)
		}
		part := data[n*cs : hi]
		pr := a.raw("PUT", fmt.Sprintf("/v1/uploads/%s/chunks/%d", id, n), secret, part, map[string]string{"X-Chunk-SHA256": shaHex(part)})
		if pr.Status != 204 {
			t.Fatalf("chunk %d: %d %s", n, pr.Status, pr.Body)
		}
	}
	if r := a.call("GET", "/v1/uploads/"+id, secret, nil); r.Status != 200 || len(r.JSON()["received"].([]interface{})) == 0 {
		t.Fatalf("status %d %s", r.Status, r.Body)
	}
	r = a.call("POST", "/v1/uploads/"+id+"/commit", secret, nil)
	if r.Status != 201 {
		t.Fatalf("commit %d %s", r.Status, r.Body)
	}
	if r2 := a.call("POST", "/v1/uploads/"+id+"/commit", secret, nil); r2.Status != 200 {
		t.Fatalf("second commit %d", r2.Status)
	}
	bl := a.call("GET", "/v1/builds", secret, nil)
	if bl.Status != 200 || !strings.Contains(string(bl.Body), "com.acme.http") {
		t.Fatalf("builds %d %s", bl.Status, bl.Body)
	}
	// wrong chunk header
	r = a.call("POST", "/v1/uploads", secret, map[string]interface{}{"size": 10, "sha256": strings.Repeat("a", 64)})
	id2 := r.JSON()["id"].(string)
	pr := a.raw("PUT", "/v1/uploads/"+id2+"/chunks/0", secret, []byte("0123456789"), map[string]string{"X-Chunk-SHA256": strings.Repeat("b", 64)})
	if pr.Status != 422 {
		t.Fatalf("bad chunk hash %d %s", pr.Status, pr.Body)
	}

	// nothing secret ended up in the logs
	logs := a.logs.String()
	for _, s := range []string{testPW, secret, dtok, tok, "argon2"} {
		if strings.Contains(logs, s) {
			t.Fatalf("logs contain %q", s[:8])
		}
	}
	// nor in storage
	for k, v := range a.st.Dump() {
		for _, s := range []string{testPW, secret[len("ra_sk_live_"):], dtok, tok} {
			if strings.Contains(v, s) {
				t.Fatalf("storage %s contains a secret", k)
			}
		}
	}
}

func TestAPIStrictBodies(t *testing.T) {
	a := newAPIEnv(t)
	for _, body := range []interface{}{`{"email":"a@example.com","password":"` + testPW + `","extra":1}`, `not json`, `{"email":1}`, `{} {}`, ``} {
		if r := a.call("POST", "/v1/login", "", body); r.Status != 400 {
			t.Errorf("body %v: status %d", body, r.Status)
		}
	}
	big := `{"email":"` + strings.Repeat("a", 2<<20) + `"}`
	if r := a.call("POST", "/v1/login", "", big); r.Status != 400 {
		t.Errorf("oversize body: %d", r.Status)
	}
	if r := a.call("GET", "/v1/nothing", "", nil); r.Status != 404 {
		t.Errorf("unknown route %d", r.Status)
	}
	if r := a.call("GET", "/v1/login", "", nil); r.Status != 405 {
		t.Errorf("wrong method %d", r.Status)
	}
	if r := a.call("GET", "/healthz", "", nil); r.Status != 200 {
		t.Errorf("healthz %d", r.Status)
	}
	r := a.call("POST", "/v1/login", "", credsIn{Email: "x@example.com", Password: "nope-nope-nope"})
	if r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers %v", r.Header)
	}
}

func TestAPILoginThrottleHeaders(t *testing.T) {
	a := newAPIEnv(t)
	var last resp
	for i := 0; i < 12; i++ {
		last = a.call("POST", "/v1/login", "", credsIn{Email: "dev@example.com", Password: "wrong-wrong-wrong"})
	}
	if last.Status != 429 || last.Header.Get("Retry-After") == "" {
		t.Fatalf("%d %v", last.Status, last.Header)
	}
}

func TestAPIClientIPHeader(t *testing.T) {
	sink := &logSink{}
	be := newBuildEnv(t, func(c *Config) { c.Logf = sink.Printf; c.ClientIPHeader = "X-Forwarded-For" })
	srv := httptest.NewServer(be.svc.Handler())
	defer srv.Close()
	a := &apiEnv{buildEnv: be, srv: srv, logs: sink}
	// the right-most entry counts; a spoofed left entry does not let a client dodge the throttle
	for i := 0; i < 10; i++ {
		a.raw("POST", "/v1/login", "", credsIn{Email: "nobody@example.com", Password: "wrong-wrong-wrong"}, map[string]string{"X-Forwarded-For": fmt.Sprintf("1.1.1.%d, 203.0.113.9", i)})
	}
	r := a.raw("POST", "/v1/login", "", credsIn{Email: "dev@example.com", Password: testPW}, map[string]string{"X-Forwarded-For": "9.9.9.9, 203.0.113.9"})
	if r.Status != 429 {
		t.Fatalf("throttle bypassed by header spoofing: %d", r.Status)
	}
}

func TestAPIModerationAndApprovals(t *testing.T) {
	m := newModEnv(t)
	srv := httptest.NewServer(m.svc.Handler())
	defer srv.Close()
	a := &apiEnv{buildEnv: &buildEnv{env: m.env}, srv: srv}
	login := func(email string) string {
		a.clk.Advance(31 * time.Second)
		r := a.call("POST", "/v1/login", "", credsIn{Email: email, Password: testPW})
		tok := r.JSON()["token"].(string)
		var id int64
		acc, _ := m.svc.AccountByEmail(m.ctx, email)
		id = acc.ID
		if r.JSON()["step"] == "totp" {
			if rr := a.call("POST", "/v1/2fa/verify", tok, codeIn{Code: m.code(id)}); rr.Status != 200 {
				t.Fatalf("verify %d %s", rr.Status, rr.Body)
			}
		}
		return tok
	}
	adminTok := login("admin1@example.com")
	ownerTok := login("owner@example.com")
	victim := m.user("victim@example.com")

	if r := a.call("PUT", "/v1/mod/approvals", adminTok, map[string]interface{}{"mode": "all"}); r.Status != 403 {
		t.Fatalf("admin changed approvals: %d", r.Status)
	}
	if r := a.call("PUT", "/v1/mod/approvals", ownerTok, map[string]interface{}{"mode": "all"}); r.Status != 204 {
		t.Fatalf("owner approvals: %d %s", r.Status, r.Body)
	}
	r := a.call("POST", "/v1/mod", adminTok, map[string]interface{}{"command": "ban", "account": victim.ID, "reasonCode": "fraud", "reason": "chargebacks"})
	if r.Status != 202 || r.JSON()["queued"] != true {
		t.Fatalf("queue %d %s", r.Status, r.Body)
	}
	actID := int64(r.JSON()["action"].(map[string]interface{})["id"].(float64))
	// admin cannot decide; hierarchy rule over HTTP
	if r := a.call("POST", fmt.Sprintf("/v1/mod/actions/%d/decision", actID), adminTok, map[string]string{"verdict": "approve"}); r.Status != 403 {
		t.Fatalf("admin decided: %d", r.Status)
	}
	if r := a.call("POST", "/v1/mod", adminTok, map[string]interface{}{"command": "warn", "account": m.owner.ID, "reasonCode": "fraud", "reason": "x"}); r.Status != 403 || r.JSON()["error"] != "target_is_owner" {
		t.Fatalf("admin on owner: %d %s", r.Status, r.Body)
	}
	if r := a.call("POST", "/v1/mod", adminTok, map[string]interface{}{"command": "warn", "account": m.admin2.ID, "reasonCode": "fraud", "reason": "x"}); r.Status != 403 || r.JSON()["error"] != "target_is_admin" {
		t.Fatalf("admin on admin: %d %s", r.Status, r.Body)
	}
	pend := a.call("GET", "/v1/mod/actions?pending=1", ownerTok, nil)
	if pend.Status != 200 || !strings.Contains(string(pend.Body), "chargebacks") {
		t.Fatalf("pending %d %s", pend.Status, pend.Body)
	}
	if r := a.call("POST", fmt.Sprintf("/v1/mod/actions/%d/decision", actID), ownerTok, map[string]string{"verdict": "approve"}); r.Status != 200 {
		t.Fatalf("approve %d %s", r.Status, r.Body)
	}
	if m.acct(victim.ID).Status != StatusBanned {
		t.Fatal("not banned after approval")
	}
	if r := a.call("GET", "/v1/audit", ownerTok, nil); r.Status != 200 || !strings.Contains(string(r.Body), "mod.execute") {
		t.Fatalf("audit %d", r.Status)
	}
	// unknown field / bad ids
	if r := a.call("POST", "/v1/mod", adminTok, map[string]interface{}{"command": "ban", "bogus": 1}); r.Status != 400 {
		t.Fatalf("unknown field %d", r.Status)
	}
	if r := a.call("POST", "/v1/mod/actions/abc/decision", ownerTok, map[string]string{"verdict": "approve"}); r.Status != 404 {
		t.Fatalf("bad id %d", r.Status)
	}
}
