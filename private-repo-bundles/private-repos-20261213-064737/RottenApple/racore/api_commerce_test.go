package racore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rottenapple/mediacheck/mediatest"
	"rottenapple/payments"
)

type capi struct {
	*musEnv
	srv *httptest.Server
}

func newCAPI(t *testing.T) *capi {
	m := newMusEnv(t)
	c := &capi{musEnv: m, srv: httptest.NewServer(m.svc.Handler())}
	t.Cleanup(c.srv.Close)
	return c
}

// tok signs in (finishing 2FA when the account has it) and returns the session token.
func (c *capi) tok(email string) string {
	c.t.Helper()
	res, err := c.svc.Login(c.ctx, LoginInput{Email: email, Password: testPW, IP: "198.51.100.7"})
	c.must(err)
	if res.Step == StepTOTP {
		sess, acct, err := c.svc.SessionFromToken(c.ctx, res.Token)
		c.must(err)
		c.clk.Advance(31e9)
		c.must(c.svc.CompleteTOTP(c.ctx, sess, c.code(acct.ID)))
	}
	return res.Token
}

func (c *capi) do(method, path, token string, body interface{}) resp {
	c.t.Helper()
	var rdr io.Reader
	ct := ""
	switch b := body.(type) {
	case nil:
	case *bytes.Buffer:
		rdr = b
	default:
		j, _ := json.Marshal(b)
		rdr, ct = bytes.NewReader(j), "application/json"
	}
	req, _ := http.NewRequest(method, c.srv.URL+path, rdr)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	return c.send(req)
}

func (c *capi) send(req *http.Request) resp {
	res, err := http.DefaultClient.Do(req)
	c.must(err)
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

func (c *capi) multi(path, token string, fields map[string]string, file, fname string, data []byte) resp {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile(file, fname)
	fw.Write(data)
	mw.Close()
	req, _ := http.NewRequest("POST", c.srv.URL+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return c.send(req)
}

func (c *capi) want(r resp, status int, code string) {
	c.t.Helper()
	if r.Status != status {
		c.t.Fatalf("want %d got %d: %s", status, r.Status, r.Body)
	}
	if code != "" && r.JSON()["error"] != code && r.JSON()["code"] != code {
		c.t.Fatalf("want code %s got %s", code, r.Body)
	}
}

func TestCommerceRoutesNeedSignIn(t *testing.T) {
	c := newCAPI(t)
	routes := []struct{ m, p string }{
		{"PUT", "/v1/owner/pricing"}, {"GET", "/v1/owner/discount-apps"}, {"PUT", "/v1/owner/discount-apps/1"},
		{"GET", "/v1/me/entitlements"}, {"GET", "/v1/me/library"}, {"GET", "/v1/me/orders"}, {"GET", "/v1/me/subscriptions"},
		{"POST", "/v1/subscriptions"}, {"POST", "/v1/subscriptions/1/cancel"}, {"POST", "/v1/subscriptions/1/resume"}, {"POST", "/v1/subscriptions/1/change"},
		{"POST", "/v1/catalog/apps/1/purchase"}, {"POST", "/v1/catalog/apps/1/claim"}, {"POST", "/v1/orders/1/refund"},
		{"GET", "/v1/dev/apps/1/products"}, {"PUT", "/v1/dev/apps/1/products"}, {"POST", "/v1/catalog/apps/1/products/gems/purchase"},
		{"POST", "/v1/catalog/apps/1/products/gems/consume"}, {"POST", "/v1/catalog/apps/1/restore"},
		{"POST", "/v1/ads"}, {"GET", "/v1/ads/mine"}, {"GET", "/v1/ads/queue"}, {"POST", "/v1/ads/1/decision"}, {"POST", "/v1/ads/1/renew"},
		{"POST", "/v1/ads/1/takedown"}, {"GET", "/v1/ads/serve"}, {"POST", "/v1/ads/1/click"}, {"POST", "/v1/ads/1/hide"}, {"GET", "/v1/ads/1/report"},
		{"GET", "/v1/staff/accounts"}, {"POST", "/v1/certs"}, {"GET", "/v1/certs/mine"}, {"GET", "/v1/certs"}, {"POST", "/v1/certs/1/decision"},
		{"POST", "/v1/music/artist"}, {"GET", "/v1/music/artist"}, {"POST", "/v1/music/artist/selfie"}, {"POST", "/v1/music/artist/proof"},
		{"GET", "/v1/music/artists/queue"}, {"GET", "/v1/music/artists/1/proof"}, {"POST", "/v1/music/artists/1/decision"},
		{"POST", "/v1/music/albums"}, {"POST", "/v1/music/tracks"}, {"POST", "/v1/music/tracks/1/takedown"}, {"GET", "/v1/music/search"},
		{"PUT", "/v1/music/tracks/1/like"}, {"DELETE", "/v1/music/tracks/1/like"}, {"GET", "/v1/music/likes"}, {"GET", "/v1/music/playlists"},
		{"POST", "/v1/music/playlists"}, {"POST", "/v1/music/playlists/1/edit"}, {"POST", "/v1/music/playlists/1/share"},
		{"POST", "/v1/music/playlists/1/collaborators"}, {"DELETE", "/v1/music/playlists/1"}, {"POST", "/v1/music/play"},
		{"POST", "/v1/music/ad-ack"}, {"POST", "/v1/music/skip"}, {"GET", "/v1/music/statement"}, {"POST", "/v1/music/rooms"},
		{"POST", "/v1/music/rooms/join"}, {"GET", "/v1/music/rooms/1"},
	}
	for _, rt := range routes {
		for _, tok := range []string{"", "garbage", "ra_sess_nope", "ra_pat_nope", "ra_sk_live_" + strings.Repeat("a", 43)} {
			if r := c.do(rt.m, rt.p, tok, nil); r.Status != 401 && r.Status != 429 {
				t.Errorf("%s %s with %q: %d", rt.m, rt.p, tok, r.Status)
			}
		}
	}
}

func TestConfigAndPricingArePublic(t *testing.T) {
	c := newCAPI(t)
	cfg := c.do("GET", "/v1/config", "", nil).JSON()
	pay := cfg["payments"].(map[string]interface{})
	if pay["fakeMoney"] != true || pay["enabled"] != true || cfg["idVerification"].(map[string]interface{})["enabled"] != true {
		t.Fatalf("%v", cfg)
	}
	// the default server (no provider) says so, and offers no test tokens
	e := newEnv(t)
	srv := httptest.NewServer(e.svc.Handler())
	defer srv.Close()
	res, _ := http.Get(srv.URL + "/v1/config")
	var d map[string]interface{}
	json.NewDecoder(res.Body).Decode(&d)
	if d["payments"].(map[string]interface{})["enabled"] != false || len(d["testPaymentTokens"].([]interface{})) != 0 || d["idVerification"].(map[string]interface{})["enabled"] != false {
		t.Fatalf("%v", d)
	}
	p := c.do("GET", "/v1/pricing", "", nil).JSON()
	plans := p["plans"].([]interface{})
	got := map[string]float64{}
	for _, x := range plans {
		m := x.(map[string]interface{})
		got[m["key"].(string)] = m["cents"].(float64)
	}
	if got["spore"] != 500 || got["blight"] != 2500 || got["qp_silver"] != 2000 || got["qp_gold"] != 3000 || got["bundle"] != 24900 {
		t.Fatalf("%v", got)
	}
}

func TestOwnerPricingOverHTTP(t *testing.T) {
	c := newCAPI(t)
	tok := c.tok("owner@example.com")
	body := map[string]interface{}{"updates": []PriceUpdate{{Key: "sub.spore", Value: 600}}}
	// no fresh 2FA step-up
	c.clk.Advance(10 * 60e9)
	c.want(c.do("PUT", "/v1/owner/pricing", tok, body), 403, "step_up_required")
	sess, _, _ := c.svc.SessionFromToken(c.ctx, tok)
	c.fresh(sess)
	c.want(c.do("PUT", "/v1/owner/pricing", tok, body), 200, "")
	p := c.do("GET", "/v1/pricing", "", nil).JSON()
	for _, x := range p["plans"].([]interface{}) {
		if m := x.(map[string]interface{}); m["key"] == "spore" && m["cents"].(float64) != 600 {
			t.Fatal("price not changed")
		}
	}
	// an admin cannot
	c.admin("adm@example.com")
	c.want(c.do("PUT", "/v1/owner/pricing", c.tok("adm@example.com"), body), 403, "forbidden")
	c.want(c.do("GET", "/v1/owner/discount-apps", c.tok("adm@example.com"), nil), 403, "forbidden")
}

func TestSubscribeOverHTTPAndTokensCannotBuy(t *testing.T) {
	c := newCAPI(t)
	u := c.user("u@example.com")
	tok := c.tok("u@example.com")
	r := c.do("POST", "/v1/subscriptions", tok, map[string]string{"plan": "spore", "method": string(payments.TokOK), "idem": "sub-http-1"})
	c.want(r, 200, "")
	r = c.do("POST", "/v1/subscriptions", tok, map[string]string{"plan": "spore", "method": string(payments.TokOK), "idem": "sub-http-1"})
	c.want(r, 200, "") // replay: same result, one charge
	ents := c.do("GET", "/v1/me/entitlements", tok, nil).JSON()["entitlements"].([]interface{})
	if len(ents) == 0 {
		t.Fatal("no entitlements after subscribing")
	}
	orders := c.do("GET", "/v1/me/orders", tok, nil).JSON()["orders"].([]interface{})
	if len(orders) != 1 {
		t.Fatalf("a replayed purchase made %d orders", len(orders))
	}
	c.want(c.do("POST", "/v1/subscriptions", tok, map[string]string{"plan": "blight", "method": string(payments.TokDeclined), "idem": "sub-http-2"}), 409, "use_plan_change")
	c.want(c.do("POST", "/v1/subscriptions", tok, map[string]string{"plan": "music", "method": string(payments.TokDeclined), "idem": "sub-http-3"}), 402, "")
	c.want(c.do("POST", "/v1/subscriptions", tok, map[string]string{"plan": "bogus", "method": "tok_ok", "idem": "x-1234567"}), 400, "")
	// a profile token (with every store permission a user can have) can read the library but never buy
	dev, dsess := c.dev("tokdev@example.com")
	pat, _ := c.newToken(dev, dsess, AppStore, ScopesFor(AppStore)[0], "store.read", "store.listings.write", "store.builds.read", "store.builds.submit", "store.billing.view")
	c.want(c.do("GET", "/v1/me/library", pat, nil), 200, "")
	c.want(c.do("GET", "/v1/me/entitlements", pat, nil), 200, "")
	for _, rt := range []struct{ m, p string }{{"POST", "/v1/subscriptions"}, {"GET", "/v1/me/orders"}, {"POST", "/v1/catalog/apps/1/purchase"}, {"POST", "/v1/ads"},
		{"POST", "/v1/music/play"}, {"POST", "/v1/catalog/apps/1/products/x/purchase"}} {
		if r := c.do(rt.m, rt.p, pat, map[string]string{"method": "tok_ok", "idem": "abcdefgh"}); r.Status != 401 {
			t.Errorf("profile token reached %s %s: %d", rt.m, rt.p, r.Status)
		}
	}
	_ = u
	// cancel and resume
	subs := c.do("GET", "/v1/me/subscriptions", tok, nil).JSON()["subscriptions"].([]interface{})
	id := int64(subs[0].(map[string]interface{})["id"].(float64))
	c.want(c.do("POST", fmt.Sprintf("/v1/subscriptions/%d/cancel", id), tok, nil), 200, "")
	c.want(c.do("POST", fmt.Sprintf("/v1/subscriptions/%d/resume", id), tok, nil), 200, "")
	c.want(c.do("POST", "/v1/subscriptions/99999/cancel", tok, nil), 404, "")
	c.balanced()
}

func TestAppPurchaseOverHTTP(t *testing.T) {
	c := newCAPI(t)
	app := c.live(1000)
	u := c.user("buyer@example.com")
	_ = u
	tok := c.tok("buyer@example.com")
	base := fmt.Sprintf("/v1/catalog/apps/%d", app.ID)
	q := c.do("GET", base+"/quote", tok, nil).JSON()
	if q["payCents"].(float64) != 1000 || q["owned"] != false {
		t.Fatalf("%v", q)
	}
	c.want(c.do("POST", base+"/claim", tok, nil), 409, "not_free")
	r := c.do("POST", base+"/purchase", tok, map[string]string{"method": "tok_ok", "idem": "buy-http-0001"})
	c.want(r, 200, "")
	lib := c.do("GET", "/v1/me/library", tok, nil).JSON()["apps"].([]interface{})
	if len(lib) != 1 {
		t.Fatalf("library: %v", lib)
	}
	oid := int64(r.JSON()["order"].(map[string]interface{})["id"].(float64))
	// a stranger cannot refund it; the buyer can for 14 days, staff any time
	c.user("stranger@example.com")
	c.want(c.do("POST", fmt.Sprintf("/v1/orders/%d/refund", oid), c.tok("stranger@example.com"), map[string]string{"reason": "x"}), 404, "")
	c.clk.Advance(15 * 24 * 3600e9)
	tok = c.tok("buyer@example.com") // the old session has expired by now
	c.want(c.do("POST", fmt.Sprintf("/v1/orders/%d/refund", oid), tok, map[string]string{"reason": "x"}), 403, "refund_window_closed")
	ot := c.tok("owner@example.com")
	c.want(c.do("POST", fmt.Sprintf("/v1/orders/%d/refund", oid), ot, map[string]string{"reason": "buyer asked"}), 200, "")
	if lib := c.do("GET", "/v1/me/library", tok, nil).JSON()["apps"].([]interface{}); len(lib) != 0 {
		t.Fatal("refunded app still in library")
	}
	c.balanced()
}

func TestAdsOverHTTP(t *testing.T) {
	c := newCAPI(t)
	adv := c.tok("adv@example.com")
	fields := map[string]string{"placement": "top", "title": "Star Drift", "about": "calm", "link": "https://example.com/x", "method": "tok_ok", "idem": "ad-http-0001"}
	r := c.multi("/v1/ads", adv, fields, "media", "a.png", mediatest.PNG(1200, 300))
	c.want(r, 200, "")
	id := int64(r.JSON()["id"].(float64))
	// same key again: same ad
	r2 := c.multi("/v1/ads", adv, fields, "media", "a.png", mediatest.PNG(1200, 300))
	if int64(r2.JSON()["id"].(float64)) != id {
		t.Fatal("replay created a second ad")
	}
	c.want(c.multi("/v1/ads", adv, map[string]string{"placement": "top", "link": "https://example.com/x", "method": "tok_ok", "idem": "ad-http-0002"}, "media", "a.png", []byte("MZ nope")), 422, "bad_media")
	c.want(c.do("POST", "/v1/ads", adv, map[string]string{}), 400, "bad_form")
	// not visible to the public until approved; the owner can see it
	media := fmt.Sprintf("/v1/ads/%d/media", id)
	c.want(c.do("GET", media, "", nil), 404, "")
	c.want(c.do("GET", media, adv, nil), 200, "")
	// review
	rev := c.tok("rev@example.com")
	q := c.do("GET", "/v1/ads/queue", rev, nil).JSON()["ads"].([]interface{})
	if len(q) != 1 {
		t.Fatal(len(q))
	}
	c.want(c.do("GET", "/v1/ads/queue", adv, nil), 403, "")
	c.want(c.do("POST", fmt.Sprintf("/v1/ads/%d/decision", id), adv, map[string]interface{}{"approve": true}), 403, "")
	c.want(c.do("POST", fmt.Sprintf("/v1/ads/%d/decision", id), rev, map[string]interface{}{"approve": true}), 200, "")
	// running: public media, with safe headers
	m := c.do("GET", media, "", nil)
	c.want(m, 200, "")
	if m.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(m.Header.Get("Content-Security-Policy"), "default-src 'none'") || m.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("headers: %v", m.Header)
	}
	// Range works
	req, _ := http.NewRequest("GET", c.srv.URL+media, nil)
	req.Header.Set("Range", "bytes=0-9")
	if pr := c.send(req); pr.Status != 206 || len(pr.Body) != 10 {
		t.Fatalf("range: %d %d", pr.Status, len(pr.Body))
	}
	// a viewer is served, clicks, hides, the advertiser reads the report
	c.viewer("v@example.com")
	vt := c.tok("v@example.com")
	s := c.do("GET", "/v1/ads/serve?placement=top", vt, nil).JSON()
	if s["ad"] == nil {
		t.Fatalf("no ad served: %v", s)
	}
	click := c.do("POST", fmt.Sprintf("/v1/ads/%d/click", id), vt, nil).JSON()
	if click["url"] != "https://example.com/x" {
		t.Fatalf("%v", click)
	}
	c.want(c.do("GET", "/v1/ads/serve?placement=bad", vt, nil), 400, "")
	rep := c.do("GET", fmt.Sprintf("/v1/ads/%d/report", id), adv, nil).JSON()
	if rep["impressions"].(float64) != 1 || rep["clicks"].(float64) != 1 {
		t.Fatalf("%v", rep)
	}
	c.want(c.do("GET", fmt.Sprintf("/v1/ads/%d/report", id), vt, nil), 404, "")
	c.want(c.do("POST", fmt.Sprintf("/v1/ads/%d/hide", id), vt, map[string]string{"reason": "boring"}), 200, "")
	if s := c.do("GET", "/v1/ads/serve?placement=top", vt, nil).JSON(); s["ad"] != nil {
		t.Fatal("hidden ad served again")
	}
	// renew adds a month; takedown refunds the unused part
	c.want(c.do("POST", fmt.Sprintf("/v1/ads/%d/renew", id), adv, map[string]string{"method": "tok_ok", "idem": "ad-renew-0001"}), 200, "")
	c.want(c.do("POST", fmt.Sprintf("/v1/ads/%d/takedown", id), vt, map[string]interface{}{"reason": "x"}), 403, "")
	c.want(c.do("POST", fmt.Sprintf("/v1/ads/%d/takedown", id), rev, map[string]interface{}{"reason": "policy"}), 200, "")
	c.balanced()
	// templates: downloads, not pages
	tl := c.do("GET", "/v1/ad-templates", "", nil).JSON()["templates"].([]interface{})
	if len(tl) == 0 {
		t.Fatal("no templates")
	}
	name := tl[0].(map[string]interface{})["name"].(string)
	tr := c.do("GET", "/v1/ad-templates/"+name+".svg", "", nil)
	if tr.Status != 200 || !strings.HasPrefix(tr.Header.Get("Content-Disposition"), "attachment") || !strings.Contains(tr.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("%d %v", tr.Status, tr.Header)
	}
	c.want(c.do("GET", "/v1/ad-templates/nope", "", nil), 404, "")
}

func TestStaffAndCertsOverHTTP(t *testing.T) {
	c := newCAPI(t)
	u := c.twofa(c.user("applicant@example.com"))
	ut := c.tok("applicant@example.com")
	at := c.tok("rev@example.com")
	c.want(c.do("GET", "/v1/staff/accounts", ut, nil), 403, "")
	l := c.do("GET", "/v1/staff/accounts?q=applicant", at, nil).JSON()["accounts"].([]interface{})
	if len(l) != 1 {
		t.Fatal(len(l))
	}
	r := c.do("POST", "/v1/certs", ut, map[string]string{"profileName": "Ada Lovelace"})
	c.want(r, 200, "")
	c.vendor.SetID(c.mustCert(u).IDRef, IDResult{Status: "verified", NameOnDocument: "Ada Lovelace", Over18: true})
	mine := c.do("GET", "/v1/certs/mine", ut, nil).JSON()
	if mine["state"] != CertReady {
		t.Fatalf("%v", mine)
	}
	q := c.do("GET", "/v1/certs", at, nil).JSON()["requests"].([]interface{})
	if len(q) != 1 {
		t.Fatal(len(q))
	}
	id := int64(q[0].(map[string]interface{})["id"].(float64))
	c.want(c.do("GET", "/v1/certs", ut, nil), 403, "")
	c.want(c.do("POST", fmt.Sprintf("/v1/certs/%d/decision", id), at, map[string]interface{}{"approve": true, "note": "ok"}), 200, "")
	if !c.acct(u.ID).HasRole(RoleDev) {
		t.Fatal("not a developer after approval")
	}
}

func (c *capi) mustCert(u *Account) *CertRequest {
	c.t.Helper()
	c.svc.mu.Lock()
	defer c.svc.mu.Unlock()
	all, err := c.svc.certsLocked(c.ctx)
	c.must(err)
	for _, x := range all {
		if x.Account == u.ID {
			return &x
		}
	}
	c.t.Fatal("no cert")
	return nil
}

func (c *capi) acct(id int64) *Account {
	a, err := c.svc.Account(c.ctx, id)
	c.must(err)
	return a
}

func TestMusicOverHTTP(t *testing.T) {
	c := newCAPI(t)
	ada := c.artist("ada@example.com", "Ada Lovelace")
	_ = ada
	at := c.tok("ada@example.com")
	// upload
	r := c.multi("/v1/music/tracks", at, map[string]string{"title": "Morning Star", "durationMs": "120000"}, "audio", "a.mp3", mediatest.MP3(4000))
	c.want(r, 200, "")
	tid := int64(r.JSON()["id"].(float64))
	c.want(c.multi("/v1/music/tracks", at, map[string]string{"title": "Bad", "durationMs": "1000"}, "audio", "a.mp3", []byte("MZ not audio at all........")), 422, "bad_audio")
	// a non-artist cannot upload
	c.user("fan@example.com")
	ft := c.tok("fan@example.com")
	c.want(c.multi("/v1/music/tracks", ft, map[string]string{"title": "x", "durationMs": "1000"}, "audio", "a.mp3", mediatest.MP3(100)), 403, "artist_not_verified")
	// search, play, stream with Range
	s := c.do("GET", "/v1/music/search?q=morn", ft, nil).JSON()["tracks"].([]interface{})
	if len(s) != 1 {
		t.Fatal(len(s))
	}
	g := c.do("POST", "/v1/music/play", ft, map[string]int64{"track": tid}).JSON()
	url := g["streamUrl"].(string)
	if g["tier"] != "free" || g["skipsLeft"].(float64) != 6 {
		t.Fatalf("%v", g)
	}
	st := c.do("GET", url, "", nil) // the stream token is the credential
	c.want(st, 200, "")
	if st.Header.Get("Content-Type") != "audio/mpeg" || st.Header.Get("X-Content-Type-Options") != "nosniff" || st.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("%v", st.Header)
	}
	req, _ := http.NewRequest("GET", c.srv.URL+url, nil)
	req.Header.Set("Range", "bytes=100-199")
	if pr := c.send(req); pr.Status != 206 || len(pr.Body) != 100 {
		t.Fatalf("range %d", pr.Status)
	}
	c.want(c.do("GET", url+"x", "", nil), 401, "")
	// skips
	left := c.do("POST", "/v1/music/skip", ft, nil).JSON()["skipsLeft"].(float64)
	if left != 5 {
		t.Fatal(left)
	}
	// ad break over HTTP carries the adBreak body
	c.approve(c.submit(PlaceTop))
	c.viewer("adult@example.com")
	adt := c.tok("adult@example.com")
	for i := 0; i < FreeAdEvery; i++ {
		c.want(c.do("POST", "/v1/music/play", adt, map[string]int64{"track": tid}), 200, "")
	}
	br := c.do("POST", "/v1/music/play", adt, map[string]int64{"track": tid})
	c.want(br, 409, "ad_break_required")
	if br.JSON()["adBreak"] == nil || br.JSON()["adBreak"].(map[string]interface{})["ad"] == nil {
		t.Fatalf("%s", br.Body)
	}
	c.want(c.do("POST", "/v1/music/ad-ack", adt, nil), 425, "ad_too_soon")
	// playlists
	pl := c.do("POST", "/v1/music/playlists", ft, map[string]interface{}{"name": "Mix", "public": false}).JSON()
	pid := int64(pl["id"].(float64))
	c.want(c.do("POST", fmt.Sprintf("/v1/music/playlists/%d/edit", pid), ft, map[string]interface{}{"op": "add", "track": tid}), 200, "")
	sh := c.do("POST", fmt.Sprintf("/v1/music/playlists/%d/share", pid), ft, map[string]bool{}).JSON()["shareToken"].(string)
	c.want(c.do("GET", "/v1/music/shared/"+sh, "", nil), 200, "")
	c.want(c.do("GET", fmt.Sprintf("/v1/music/playlists/%d", pid), "", nil), 404, "") // private
	c.want(c.do("GET", "/v1/music/shared/"+strings.Repeat("a", 24), "", nil), 404, "")
	c.want(c.do("PUT", fmt.Sprintf("/v1/music/tracks/%d/like", tid), ft, nil), 200, "")
	if l := c.do("GET", "/v1/music/likes", ft, nil).JSON()["tracks"].([]interface{}); len(l) != 1 {
		t.Fatal(len(l))
	}
	// statement: owner only
	c.want(c.do("GET", "/v1/music/statement?month=2026-10&poolCents=10000", ft, nil), 403, "")
	ot := c.tok("owner@example.com")
	stt := c.do("GET", "/v1/music/statement?month=2026-10&poolCents=10000", ot, nil).JSON()
	if len(stt["payouts"].([]interface{})) != 1 {
		t.Fatalf("%v", stt)
	}
	// takedown
	c.want(c.do("POST", fmt.Sprintf("/v1/music/tracks/%d/takedown", tid), ft, map[string]string{"reason": "x"}), 403, "")
	c.want(c.do("POST", fmt.Sprintf("/v1/music/tracks/%d/takedown", tid), c.tok("rev@example.com"), map[string]string{"reason": "dmca"}), 200, "")
	c.want(c.do("GET", url, "", nil), 404, "")
}

func TestMusicRoomsOverHTTPAndWS(t *testing.T) {
	c := newCAPI(t)
	c.user("host@example.com")
	ht := c.tok("host@example.com")
	r := c.do("POST", "/v1/music/rooms", ht, nil).JSON()
	id, code := int64(r["id"].(float64)), r["code"].(string)
	c.user("g@example.com")
	gt := c.tok("g@example.com")
	c.want(c.do("GET", fmt.Sprintf("/v1/music/rooms/%d", id), gt, nil), 404, "")
	c.want(c.do("POST", "/v1/music/rooms/join", gt, map[string]string{"code": "WRONG"}), 404, "")
	c.want(c.do("POST", "/v1/music/rooms/join", gt, map[string]string{"code": code}), 200, "")
	st := c.do("GET", fmt.Sprintf("/v1/music/rooms/%d", id), gt, nil).JSON()
	if st["state"].(map[string]interface{})["hostId"] == nil {
		t.Fatalf("%v", st)
	}
	// the WebSocket route is the same hub (covered in depth in musichub_test.go)
	h := &hubEnv{musEnv: c.musEnv, srv: c.srv, path: "/v1/music/rooms/%d/ws"}
	w := h.dial(id, ht)
	if s := w.next("state"); s.Code != code {
		t.Fatalf("%+v", s)
	}
}
